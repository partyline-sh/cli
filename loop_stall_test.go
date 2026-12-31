package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func stallTick(t *testing.T, id string, now time.Time, table map[int]jobsObservedProcess) *loopRun {
	t.Helper()
	if err := withRunLock(id, func(r *loopRun) error { return loopWatchRun(r, now, table) }); err != nil {
		t.Fatal(err)
	}
	r, err := loadLoopRun(id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func stallEvents(t *testing.T, id, kind string) []loopEvent {
	t.Helper()
	events, err := loopEvents(id)
	if err != nil {
		t.Fatal(err)
	}
	var out []loopEvent
	for _, e := range events {
		if e.Type == kind {
			out = append(out, e)
		}
	}
	return out
}

func stallRun(t *testing.T, state string) (*loopRun, time.Time) {
	t.Helper()
	r := testLoopRun(t, t.TempDir())
	r.Batch, r.Round, r.Builds = "abcdef", 1, 1
	if err := r.set(state, "phase started", "phase_started", nil); err != nil {
		t.Fatal(err)
	}
	return r, time.Now().Add(time.Second)
}

func TestStallBuilderRestartsOnceThenFailsAndNotifies(t *testing.T) {
	outbox, _, _ := pushAlertFixture(t)
	r, now := stallRun(t, loopBuilding)
	before := len(startedBuilders)
	stallTick(t, r.ID, now, nil)
	r = stallTick(t, r.ID, now.Add(16*time.Minute), nil)
	if r.State != loopBuilding || r.Builds != 2 || len(startedBuilders) != before+1 {
		t.Fatalf("restart: %+v", r)
	}
	events := stallEvents(t, r.ID, "stalled")
	if len(events) != 1 || !strings.Contains(events[0].Note, "building: no builder process") {
		t.Fatalf("events: %+v", events)
	}
	// Observation caches may be removed or lost across watcher restarts. The
	// stalled event must still enforce the one-restart limit.
	if err := os.Remove(loopFile(r.ID, loopStallFile)); err != nil {
		t.Fatal(err)
	}
	r = stallTick(t, r.ID, now.Add(32*time.Minute), nil)
	if r.State != loopFailed || len(startedBuilders) != before+1 {
		t.Fatalf("second stall: %+v", r)
	}
	failed := stallEvents(t, r.ID, "failed")
	if len(failed) != 1 || failed[0].Data["reason"] != "stalled" || !strings.Contains(r.Note, "15 minutes") {
		t.Fatalf("failure: %+v", failed)
	}
	if n, err := outbox.Backlog(); err != nil || n != 1 {
		t.Fatalf("failure notification: %d %v", n, err)
	}
	stallTick(t, r.ID, now.Add(48*time.Minute), nil)
	if len(stallEvents(t, r.ID, "failed")) != 1 {
		t.Fatal("notified again")
	}
}

func TestStallLiveCheckForFortyMinutesThenGone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopChecking)
	old := spawnRound
	defer func() { spawnRound = old }()
	restarts := 0
	spawnRound = func(id string, n int) error {
		restarts++
		if id != r.ID || n != 1 {
			t.Fatal(id, n)
		}
		return nil
	}
	table := map[int]jobsObservedProcess{42: {PID: 42, Command: fmt.Sprintf("%s loop _round %s 1", selfExe(), r.ID)}}
	stallTick(t, r.ID, now, table)
	stallTick(t, r.ID, now.Add(40*time.Minute), table)
	stallTick(t, r.ID, now.Add(54*time.Minute), nil)
	if restarts != 0 || len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatal("live or recently exited check stalled")
	}
	stallTick(t, r.ID, now.Add(56*time.Minute), nil)
	if restarts != 1 {
		t.Fatal("dead check not restarted", restarts)
	}
}

func TestStallNeverWatchesSessionWorkOrPerson(t *testing.T) {
	for _, state := range []string{loopAwaiting, loopAwaitYou, loopPaused, loopRevising, loopBuilding} {
		for _, batch := range []bool{false, true} {
			if state == loopBuilding && batch {
				continue
			}
			t.Run(fmt.Sprintf("%s/batch=%v", state, batch), func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				r, now := stallRun(t, state)
				if !batch {
					r.Batch = ""
					if err := r.save(loopEvent{Type: "session_owned"}); err != nil {
						t.Fatal(err)
					}
				}
				stallTick(t, r.ID, now, nil)
				got := stallTick(t, r.ID, now.Add(72*time.Hour), nil)
				if got.State != state || len(stallEvents(t, r.ID, "stalled")) != 0 {
					t.Fatalf("session/person wait changed: %+v", got)
				}
				if _, err := os.Stat(loopFile(r.ID, loopStallFile)); !os.IsNotExist(err) {
					t.Fatal("unwatched phase has watchdog state", err)
				}
			})
		}
	}
}

func TestStallEventAndOutputGrowthResetClock(t *testing.T) {
	for _, progress := range []string{"event", "output"} {
		t.Run(progress, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			r, now := stallRun(t, loopBuilding)
			stallTick(t, r.ID, now, nil)
			if progress == "event" {
				reviewEvent(r, "progress", nil)
			} else {
				if err := os.WriteFile(builderFile(r.ID, r.Builds, "report.md"), []byte("partial output"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			stallTick(t, r.ID, now.Add(14*time.Minute), nil)
			stallTick(t, r.ID, now.Add(28*time.Minute), nil)
			if len(stallEvents(t, r.ID, "stalled")) != 0 {
				t.Fatal("progress ignored")
			}
			stallTick(t, r.ID, now.Add(30*time.Minute), nil)
			if len(stallEvents(t, r.ID, "stalled")) != 1 {
				t.Fatal("inactivity after progress ignored")
			}
		})
	}
}

func TestStallWatchInspectionFailureDoesNotRestart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopBuilding)
	old := loopWatchProcesses
	defer func() { loopWatchProcesses = old }()
	loopWatchProcesses = func() (map[int]jobsObservedProcess, error) { return nil, fmt.Errorf("ps unavailable") }
	loopsWatch(now.Add(16 * time.Minute))
	if len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatal("inspection failure treated as absence")
	}
	loopWatchProcesses = func() (map[int]jobsObservedProcess, error) { return nil, nil }
	loopsWatch(now.Add(16 * time.Minute))
	if len(stallEvents(t, r.ID, "stalled")) != 1 {
		t.Fatal("watcher did not recover existing inactive run")
	}
}

func TestStallBuilderLaunchFailureStillConsumesItsRetry(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopBuilding)
	old := startLoopBuilder
	defer func() { startLoopBuilder = old }()
	calls := 0
	startLoopBuilder = func(*loopRun, string, bool) error { calls++; return fmt.Errorf("worker unavailable") }
	stallTick(t, r.ID, now, nil)
	r = stallTick(t, r.ID, now.Add(16*time.Minute), nil)
	if r.State != loopBuilding || calls != 1 || len(stallEvents(t, r.ID, "builder_failed")) != 1 {
		t.Fatal("retry not recorded as failed", r, calls)
	}
	r = stallTick(t, r.ID, now.Add(32*time.Minute), nil)
	if r.State != loopFailed || calls != 1 {
		t.Fatal("launch failure granted another retry", r, calls)
	}
}

func TestStallDoesNotScanProcessesWithoutWatchedRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, now := stallRun(t, loopAwaiting)
	old := loopWatchProcesses
	defer func() { loopWatchProcesses = old }()
	loopWatchProcesses = func() (map[int]jobsObservedProcess, error) {
		t.Fatal("unnecessary process inspection")
		return nil, nil
	}
	loopsWatch(now.Add(72 * time.Hour))
	if len(stallEvents(t, r.ID, "stalled")) != 0 {
		t.Fatal("waiting loop stalled")
	}
}
