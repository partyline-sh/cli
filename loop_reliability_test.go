package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFinalSubmissionCompletesWithNoExtraBuilder(t *testing.T) {
	oldStart, oldReview := startLoopBuilder, runReviewerContractor
	defer func() { startLoopBuilder, runReviewerContractor = oldStart, oldReview }()
	launches := 0
	startLoopBuilder = func(*loopRun, string, bool) error { launches++; return nil }
	runReviewerContractor = func(context.Context, reviewAt, loopEngine, string, string) (string, loopTokens, error) {
		return approve, loopTokens{}, nil
	}
	for _, ok := range []bool{false, true} {
		t.Setenv("HOME", t.TempDir())
		repo, write := loopRepo(t)
		r := testLoopRun(t, repo)
		r.Base, _ = gitLoop(repo, "rev-parse", "HEAD")
		write("export.go", "package main\n")
		if ok {
			write("export.csv", "number\n1\n")
		}
		r.Round = loopMaxRounds
		_ = r.set(loopChecking, "", "ready", nil)
		loopRunRound(r, r.Round)
		r, _ = loadLoopRun(r.ID)
		want := loopFailed
		if ok {
			want = loopPRReady
		}
		if launches != 0 || r.State != want {
			t.Fatalf("passing=%t: state=%s note=%q additional builders=%d", ok, r.State, r.Note, launches)
		}
	}
}

func TestBuilderRecoveryHonorsSubmissionLimit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	r := testLoopRun(t, repo)
	r.Batch, r.Round, r.Builds = r.ID, loopMaxRounds, loopMaxRounds
	_ = r.set(loopBuilding, "", "builder_started", nil)
	oldStart := startLoopBuilder
	defer func() { startLoopBuilder = oldStart }()
	startLoopBuilder = func(*loopRun, string, bool) error {
		t.Fatal("builder started without a remaining review slot")
		return nil
	}
	builderAgain(r.ID, r.Builds, true, false, "builder stopped", "resume")
	r, _ = loadLoopRun(r.ID)
	if r.State != loopFailed || !strings.Contains(r.Note, "6 rounds") {
		t.Fatalf("state=%s note=%q", r.State, r.Note)
	}
}

func TestAcceptanceInfrastructureAndTreeChangePause(t *testing.T) {
	for _, command := range []string{"exit 127", "echo changed >> main.go"} {
		t.Run(command, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			repo, _ := loopRepo(t)
			r := testLoopRun(t, repo)
			brief := strings.Replace(goodBrief, "test -f export.csv", command, 1)
			if err := os.WriteFile(loopFile(r.ID, "brief-1.md"), []byte(brief), 0o600); err != nil {
				t.Fatal(err)
			}
			r.Round = 1
			_ = r.set(loopChecking, "", "ready", nil)
			loopRunRound(r, 1)
			r, _ = loadLoopRun(r.ID)
			if r.State != loopPaused || r.PausedFrom != loopChecking || r.Round != 1 {
				t.Fatalf("state=%s paused from=%s round=%d note=%q", r.State, r.PausedFrom, r.Round, r.Note)
			}
		})
	}
}

func TestBaselineCannotSuppressNewTestInFailingCommand(t *testing.T) {
	before := loopCheck{Cmd: "go test ./...", Exit: 1, Failures: checkFailureNames("--- FAIL: TestA (0.01s)")}
	for _, addition := range []string{"--- FAIL: TestB/subcase (0.02s)", "FAIL\texample.com/tool\t[build failed]", "FAIL\texample.com/tool\t[setup failed]"} {
		now := loopCheck{Cmd: before.Cmd, Exit: 1, Failures: checkFailureNames("--- FAIL: TestA (0.01s)\n" + addition)}
		if len(before.Failures) != 1 || len(now.Failures) != 2 || len(newFailures([]loopCheck{now}, []loopCheck{before})) != 1 {
			t.Fatalf("baseline hid a new failure: %v => %v", before.Failures, now.Failures)
		}
	}
}

func TestReviewRepairsCitationOnceAndPausesIfStillUnverified(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, write := loopRepo(t)
	r := testLoopRun(t, repo)
	r.Base, _ = gitLoop(repo, "rev-parse", "HEAD")
	write("export.go", "package main\n")
	write("export.csv", "number\n1\n")
	old := runReviewerContractor
	defer func() { runReviewerContractor = old }()
	var labels []string
	runReviewerContractor = func(_ context.Context, at reviewAt, _ loopEngine, _, _ string) (string, loopTokens, error) {
		labels = append(labels, at.label)
		return p1("export.go", "a nonexistent citation"), loopTokens{}, nil
	}
	r.Round = 1
	_ = r.set(loopChecking, "", "ready", nil)
	loopRunRound(r, 1)
	r, _ = loadLoopRun(r.ID)
	if strings.Join(labels, ",") != "r1-1,r1-1-repair" || r.State != loopPaused || !strings.Contains(r.Note, "unverified") {
		t.Fatalf("review attempts=%v state=%s note=%q", labels, r.State, r.Note)
	}
}

func TestLoopModesRequireIndependentReview(t *testing.T) {
	quick := &loopConfig{Mode: loopModeQuick, Reviewers: [][]string{{"codex"}}}
	if err := quick.validate(); err != nil {
		t.Fatal(err)
	}
	if err := quick.validateQuickBuilders([]string{"codex:gpt-5"}); err == nil {
		t.Fatal("Quick allowed the builder's engine in its only reviewer slot")
	}
	strict := &loopConfig{Mode: loopModeStrict, Reviewers: [][]string{{"codex:gpt-5"}, {"codex:gpt-5.1"}}}
	if err := strict.validate(); err == nil {
		t.Fatal("Strict allowed both primaries to come from the same engine")
	}
	strict.Reviewers[1] = []string{"claude:opus", "codex:gpt-5.1"}
	if err := strict.validate(); err != nil {
		t.Fatal(err)
	}
	if problem := reviewModeProblem(&loopRun{Config: strict}, []loopReview{{Engine: "codex:gpt-5", Verdict: "approve"}, {Engine: "codex:gpt-5.1", Verdict: "approve"}}); problem == "" {
		t.Fatal("Strict allowed failover to remove engine independence")
	}
}

func TestChangedAcceptanceEvidenceCanResubmitTheSameTree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, write := loopRepo(t)
	r := testLoopRun(t, repo)
	r.Base, _ = gitLoop(repo, "rev-parse", "HEAD")
	brief := strings.Replace(goodBrief, "test -f export.csv\n- file: export.go", "grep -q passed .ptln/evidence.txt\n- file: .ptln/evidence.txt", 1)
	if err := os.WriteFile(loopFile(r.ID, "brief-1.md"), []byte(brief), 0o600); err != nil {
		t.Fatal(err)
	}
	write(".ptln/evidence.txt", "failed\n")
	oldReview := runReviewerContractor
	defer func() { runReviewerContractor = oldReview }()
	runReviewerContractor = func(context.Context, reviewAt, loopEngine, string, string) (string, loopTokens, error) {
		return approve, loopTokens{}, nil
	}
	r.Round = 1
	_ = r.set(loopChecking, "", "ready", nil)
	loopRunRound(r, 1)
	r, _ = loadLoopRun(r.ID)
	if r.State != loopBuilding {
		t.Fatalf("first checks: %s %q", r.State, r.Note)
	}
	tree := r.LastTree
	write(".ptln/evidence.txt", "passed\n")
	r.Round = 2
	_ = r.set(loopChecking, "", "ready", nil)
	loopRunRound(r, 2)
	r, _ = loadLoopRun(r.ID)
	if r.State != loopPRReady || r.LastTree != tree {
		t.Fatalf("evidence-only submission: %s %q, tree %s -> %s", r.State, r.Note, tree, r.LastTree)
	}
}

func TestStrictReviewRetriesTheConflictingFallbackSlot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	r := testLoopRun(t, repo)
	r.Config = &loopConfig{Mode: loopModeStrict, Failover: true, Reviewers: [][]string{{"codex"}, {"claude", "codex:alternate"}}}
	if err := recordReviewerLimit("claude", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	oldReview := runReviewerContractor
	defer func() { runReviewerContractor = oldReview }()
	count := make(chan string, 8)
	runReviewerContractor = func(_ context.Context, _ reviewAt, e loopEngine, _, _ string) (string, loopTokens, error) {
		count <- e.String()
		return approve, loopTokens{}, nil
	}
	snap, err := takeSnapshot(repo, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Cleanup()
	const prefix = "r1-"
	reviews := reviewRunSnapshot(r, snap, nil, "prompt", "", prefix)
	if problem := reviewModeProblem(r, reviews); problem == "" || len(count) != 2 {
		t.Fatalf("reviews=%+v, launches=%d", reviews, len(count))
	}
	<-count
	<-count
	invalidateConflictingReviews(r, prefix, reviews)
	if err := clearReviewerLimits(); err != nil {
		t.Fatal(err)
	}
	reviews = reviewRunSnapshot(r, snap, nil, "prompt", "", prefix)
	if problem := reviewModeProblem(r, reviews); problem != "" || len(count) != 1 || <-count != "claude" {
		t.Fatalf("expected only the independent primary to retry: %+v, launches=%d", reviews, len(count))
	}
}

func TestShortReviewEvidenceNeedsExactLine(t *testing.T) {
	repo, write := loopRepo(t)
	write("sample.py", "def eligible(n):\n    return n > 18\n")
	f := loopFinding{File: "sample.py", Priority: "P1", Claim: "18 is excluded", Line: 2, Quote: "return n > 18"}
	if why := checkFinding(f, repo); why != "" {
		t.Fatal(why)
	}
	for _, tc := range []struct {
		line  int
		quote string
	}{{1, "return n > 18"}, {2, "return n > 1"}, {2, "return n>18"}, {2, "18"}} {
		f.Line, f.Quote = tc.line, tc.quote
		if checkFinding(f, repo) == "" {
			t.Errorf("accepted %v", tc)
		}
	}
}
