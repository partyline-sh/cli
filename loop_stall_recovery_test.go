package main

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestStallReviewResetNeedsLiveController(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopChecking)
	r.CheckPhase = "review"
	if err := r.save(loopEvent{Type: "review_started"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loopFile(r.ID, waitingResetFile), []byte(now.Add(3*time.Hour).Format(time.RFC3339)), 0600); err != nil {
		t.Fatal(err)
	}
	table := map[int]jobsObservedProcess{42: {PID: 42, Command: fmt.Sprintf("%s loop _round %s 1", selfExe(), r.ID)}}
	stallTick(t, r.ID, now, table)
	stallTick(t, r.ID, now.Add(time.Hour), table)
	if len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatal("live limit wait stalled")
	}
	old := spawnRound
	defer func() { spawnRound = old }()
	calls := 0
	spawnRound = func(string, int) error { calls++; return nil }
	stallTick(t, r.ID, now.Add(76*time.Minute), nil)
	if calls != 1 {
		t.Fatal("dead controller's marker prevented recovery", calls)
	}
	if loopPhaseAliveAt(r, "review", table, now.Add(4*time.Hour)) {
		t.Fatal("expired marker counted")
	}
}

func TestStallCheckProcessOutlivesController(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopChecking)
	identity := loopCheckProcess{PID: 42, PGID: 42, Start: "recorded start"}
	writeLoopJSON(r.ID, "checks-1.log.process.json", identity)
	table := map[int]jobsObservedProcess{42: {PID: 42, PGID: 42, StartTime: identity.Start, Command: "check command"}}
	stallTick(t, r.ID, now, table)
	stallTick(t, r.ID, now.Add(40*time.Minute), table)
	if len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatal("live orphan check stalled")
	}
	table[42] = jobsObservedProcess{PID: 42, PGID: 42, StartTime: "reused pid"}
	if loopPhaseAlive(r, loopChecking, table) {
		t.Fatal("reused pid counted")
	}
	old := spawnRound
	defer func() { spawnRound = old }()
	calls := 0
	spawnRound = func(string, int) error { calls++; return nil }
	stallTick(t, r.ID, now.Add(56*time.Minute), nil)
	if calls != 1 {
		t.Fatal("exited check not recovered", calls)
	}
}

func TestStallLegacyReviewAndAgreementOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopChecking)
	reviewEvent(r, "phase_done", map[string]any{"round": r.Round, "phase": "review_snapshot"})
	if loopWatchedPhase(r) != "review" {
		t.Fatal("legacy review treated as checks")
	}
	stallTick(t, r.ID, now, nil)
	path := loopFile(r.ID, "review-a1-1.json")
	if err := os.WriteFile(path, []byte("completed agreement"), 0600); err != nil {
		t.Fatal(err)
	}
	stallTick(t, r.ID, now.Add(14*time.Minute), nil)
	stallTick(t, r.ID, now.Add(28*time.Minute), nil)
	if len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatal("agreement growth ignored")
	}
	old := spawnRound
	defer func() { spawnRound = old }()
	spawnRound = func(string, int) error { return nil }
	r = stallTick(t, r.ID, now.Add(30*time.Minute), nil)
	if r.CheckPhase != "review" {
		t.Fatal("legacy recovery would run checks")
	}
}

func TestStallPendingDetectionResumesAfterStopFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopChecking)
	r.CheckPhase = "review"
	if err := r.save(loopEvent{Type: "review_started"}); err != nil {
		t.Fatal(err)
	}
	oldStop, oldSpawn := loopStopWaiter, spawnRound
	defer func() { loopStopWaiter, spawnRound = oldStop, oldSpawn }()
	calls := 0
	spawnRound = func(string, int) error { calls++; return nil }
	loopStopWaiter = func(*loopRun, string, map[int]jobsObservedProcess) error { return fmt.Errorf("stop unavailable") }
	stallTick(t, r.ID, now, nil)
	err := withRunLock(r.ID, func(cur *loopRun) error { return loopWatchRun(cur, now.Add(16*time.Minute), nil) })
	if err == nil || calls != 0 {
		t.Fatal("expected pending detection", err, calls)
	}
	if len(stallEvents(t, r.ID, "stall_restart_attempted")) != 0 {
		t.Fatal("stop failure consumed retry")
	}
	if err := os.Remove(loopFile(r.ID, loopStallFile)); err != nil {
		t.Fatal(err)
	}
	loopStopWaiter = func(*loopRun, string, map[int]jobsObservedProcess) error { return nil }
	r = stallTick(t, r.ID, now.Add(17*time.Minute), nil)
	if calls != 1 || r.State != loopChecking || len(stallEvents(t, r.ID, "stalled")) != 1 {
		t.Fatal("pending restart lost", calls, r)
	}
	r = stallTick(t, r.ID, now.Add(33*time.Minute), nil)
	if calls != 1 || r.State != loopFailed {
		t.Fatal("retry budget lost", calls, r)
	}
}

func TestStallWatchThrottlesAndSkipsUnchangedWrites(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopBuilding)
	old, last := loopWatchProcesses, loopWatchLast
	defer func() { loopWatchProcesses, loopWatchLast = old, last }()
	loopWatchLast = time.Time{}
	calls := 0
	loopWatchProcesses = func() (map[int]jobsObservedProcess, error) { calls++; return nil, nil }
	loopsWatch(now)
	path := loopFile(r.ID, loopStallFile)
	stamp := now.Add(-time.Hour)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	// Compare against the stored timestamp: filesystem precision can differ
	// from the nanoseconds supplied to Chtimes.
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	loopsWatch(now.Add(2 * time.Second))
	loopsWatch(now.Add(time.Minute))
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || !st.ModTime().Equal(before.ModTime()) {
		t.Fatal("scan or unchanged write repeated", calls, st.ModTime())
	}
}
