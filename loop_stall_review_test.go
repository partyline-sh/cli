package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStallReviewsAndBaselineRestartOnce(t *testing.T) {
	for _, phase := range []string{loopBaseline, loopChecking, "review", loopBatchRev, loopScopeRev} {
		t.Run(phase, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			state := phase
			if phase == "review" {
				state = loopChecking
			}
			r, now := stallRun(t, state)
			if phase == "review" {
				r.CheckPhase = "review"
				if err := r.save(loopEvent{Type: "review_started"}); err != nil {
					t.Fatal(err)
				}
			}
			oldRound, oldBatch, oldScope := spawnRound, spawnBatchReview, spawnScopeReview
			defer func() { spawnRound, spawnBatchReview, spawnScopeReview = oldRound, oldBatch, oldScope }()
			calls := 0
			spawnRound = func(id string, n int) error {
				calls++
				want := 1
				if phase == loopBaseline {
					want = 0
				}
				if id != r.ID || n != want {
					t.Fatal(id, n)
				}
				return nil
			}
			spawnBatchReview = func(string) error { calls++; return nil }
			spawnScopeReview = func(string) error { calls++; return nil }
			stallTick(t, r.ID, now, nil)
			r = stallTick(t, r.ID, now.Add(16*time.Minute), nil)
			if calls != 1 || r.State != state {
				t.Fatalf("restart %d %+v", calls, r)
			}
			if phase == "review" && (r.CheckPhase != "review" || r.ReviewRestart != 1) {
				t.Fatal("review restart would repeat checks", r)
			}
			r = stallTick(t, r.ID, now.Add(32*time.Minute), nil)
			if calls != 1 || r.State != loopFailed || len(stallEvents(t, r.ID, "stalled")) != 2 {
				t.Fatalf("second stall %d %+v", calls, r)
			}
		})
	}
}

func TestStallOnlyCurrentWorkerCounts(t *testing.T) {
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home with spaces"))
	r, now := stallRun(t, loopBuilding)
	c := &contractor{ID: newContractorID(), Loop: r.ID, Round: r.Round, Role: "builder", State: "running"}
	c.Argv = []string{selfExe(), "loop", "_build", r.ID, "1", "claude", c.ID}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	r.Builder = c.ID
	if err := r.save(loopEvent{Type: "builder_started"}); err != nil {
		t.Fatal(err)
	}
	// A stale "running" record does not count, but its actual process does.
	if loopPhaseAlive(r, loopBuilding, nil) {
		t.Fatal("record alone counted")
	}
	table := map[int]jobsObservedProcess{42: {PID: 42, Command: strings.Join(c.Argv, " ")}}
	if !loopPhaseAlive(r, loopBuilding, table) {
		t.Fatal("builder process ignored")
	}
	stallTick(t, r.ID, now, table)
	stallTick(t, r.ID, now.Add(40*time.Minute), table)
	if len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatal("live builder stalled")
	}
	r.Builder = "another"
	if loopPhaseAlive(r, loopBuilding, table) {
		t.Fatal("old builder counted")
	}
	r.CheckPhase, r.State = "review", loopChecking
	c.Role, c.Title = "reviewer", "review r1-1"
	c.Argv = []string{selfExe(), "loop", "_review", r.ID, loopFile(r.ID, "review-r1-1.prompt.md"), "claude", t.TempDir(), c.ID}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	table[42] = jobsObservedProcess{PID: 42, Command: strings.Join(c.Argv, " ")}
	if !loopPhaseAlive(r, "review", table) {
		t.Fatal("reviewer process ignored")
	}
	r.Round = 2
	if loopPhaseAlive(r, "review", table) {
		t.Fatal("old reviewer counted")
	}
	r.Round = 1
	controller := map[int]jobsObservedProcess{43: {PID: 43, Command: fmt.Sprintf("%s loop _round %s 1", selfExe(), r.ID)}}
	if loopPhaseAlive(r, "review", controller) {
		t.Fatal("waiting controller counted as reviewer")
	}
}

func TestStallSessionRevisionOfApprovedQueuedStep(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopRevising)
	b := &loopBatch{ID: r.Batch, Hashes: []string{"approved"}, Briefs: []string{goodBrief}, Runs: []string{r.ID}}
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	stallTick(t, r.ID, now, nil)
	r = stallTick(t, r.ID, now.Add(3*time.Hour), nil)
	if r.State != loopRevising || len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatalf("session's queued revision changed: %+v", r)
	}
}

func TestStallRetryBudgetSurvivesProgressAndResetsForNextRound(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopBuilding)
	stallTick(t, r.ID, now, nil)
	r = stallTick(t, r.ID, now.Add(16*time.Minute), nil)
	reviewEvent(r, "progress", nil)
	stallTick(t, r.ID, now.Add(20*time.Minute), nil)
	r = stallTick(t, r.ID, now.Add(36*time.Minute), nil)
	if r.State != loopFailed {
		t.Fatal("progress granted another retry")
	}
	// Another round is a different phase occurrence, with its own single retry.
	r.Round++
	if err := r.set(loopChecking, "next round", "ready", nil); err != nil {
		t.Fatal(err)
	}
	old := spawnRound
	defer func() { spawnRound = old }()
	calls := 0
	spawnRound = func(string, int) error { calls++; return nil }
	stallTick(t, r.ID, now.Add(40*time.Minute), nil)
	if calls != 1 {
		t.Fatal("next round inherited exhausted budget", calls)
	}
}

func TestStallReviewResumeUsesCheckedTreeWithoutRunningChecks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, write := loopRepo(t)
	r := testLoopRun(t, repo)
	r.Base, _ = gitLoop(repo, "rev-parse", "HEAD")
	write("export.go", "package main\n", "export.csv", "number\n1\n")
	tree, err := workTreeID(repo)
	if err != nil {
		t.Fatal(err)
	}
	r.Round = 2
	if err := r.set(loopChecking, "checking", "ready", nil); err != nil {
		t.Fatal(err)
	}
	r.CheckPhase = "review"
	// This command must never run when the watchdog resumes the review phase.
	r.Checks = []string{"exit 99"}
	if err := r.save(loopEvent{Type: "review_started"}); err != nil {
		t.Fatal(err)
	}
	checks := loopCheckRound{Tree: tree, Checks: []loopCheck{{Cmd: "true", Exit: 0}}}
	writeLoopJSON(r.ID, "checks-2.json", checks)
	before, err := os.ReadFile(loopFile(r.ID, "checks-2.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate interruption after this round wrote its result but before its
	// transition. Its persisted input must still describe completed round 1.
	prior := loopReviewState{Round: 1, Tree: tree, Brief: briefHash(latestBrief(r)), Reviews: 1}
	writeLoopJSON(r.ID, loopReviewStateFile, prior)
	if _, valid, err := loopReviewPrior(r, 2, latestBrief(r)); err != nil || !valid {
		t.Fatal(valid, err)
	}
	writeLoopJSON(r.ID, loopReviewStateFile, loopReviewState{Round: 2, Tree: tree, Brief: prior.Brief, Reviews: 2})
	old := runReviewer
	defer func() { runReviewer = old }()
	calls := 0
	runReviewer = func(context.Context, loopEngine, string, string) (string, loopTokens, error) {
		calls++
		return approve, loopTokens{}, nil
	}
	loopRestartReview(r, 2)
	got, err := loadLoopRun(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(loopFile(r.ID, "checks-2.json"))
	if err != nil {
		t.Fatal(err)
	}
	var completed loopReviewState
	readLoopJSON(r.ID, loopReviewStateFile, &completed)
	if completed.Round != 2 || completed.Reviews != 2 {
		t.Fatalf("submission counted twice: %+v", completed)
	}
	if got.State != loopPRReady || calls != 1 || string(before) != string(after) {
		t.Fatalf("review resume: state=%s calls=%d checks changed=%v", got.State, calls, string(before) != string(after))
	}
}

func TestStallReviewRestartReusesCachedReplies(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := testLoopRun(t, t.TempDir())
	old := runReviewer
	defer func() { runReviewer = old }()
	calls := 0
	runReviewer = func(context.Context, loopEngine, string, string) (string, loopTokens, error) {
		calls++
		return approve, loopTokens{}, nil
	}
	snap := &loopSnapshot{Dir: r.Repo, Tree: "checked-tree"}
	run := func() {
		reviewSnapshot(snap, []loopEngine{{Name: "claude"}}, "prompt", "", loopDir(r.ID), "r1-", nil, r)
	}
	run()
	run()
	if calls != 1 {
		t.Fatal("normal cache reuse changed", calls)
	}
	r.ReviewRestart++
	run()
	if calls != 1 {
		t.Fatal("stall restart discarded a completed reply", calls)
	}
}
