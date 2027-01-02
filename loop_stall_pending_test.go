package main

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestStallPendingRestartCancelledByProgress(t *testing.T) {
	for _, progress := range []string{"process", "output", "event"} {
		t.Run(progress, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			r, now := stallRun(t, loopChecking)
			r.CheckPhase = "review"
			if err := r.save(loopEvent{Type: "review_started"}); err != nil {
				t.Fatal(err)
			}
			oldStop, oldSpawn := loopStopWaiter, spawnRound
			t.Cleanup(func() { loopStopWaiter, spawnRound = oldStop, oldSpawn })
			stops, starts := 0, 0
			loopStopWaiter = func(*loopRun, string, map[int]jobsObservedProcess) error {
				stops++
				return fmt.Errorf("stop unavailable")
			}
			spawnRound = func(string, int) error { starts++; return nil }
			stallTick(t, r.ID, now, nil)
			err := withRunLock(r.ID, func(cur *loopRun) error {
				return loopWatchRun(cur, now.Add(16*time.Minute), nil)
			})
			if err == nil || stops != 1 {
				t.Fatal("expected pending restart", stops, err)
			}
			var table map[int]jobsObservedProcess
			switch progress {
			case "process":
				c := &contractor{ID: newContractorID(), Loop: r.ID, Round: r.Round, Role: "reviewer", Title: "review r1-1", Argv: []string{"fake-reviewer", r.ID}}
				if err := c.save(); err != nil {
					t.Fatal(err)
				}
				table = map[int]jobsObservedProcess{42: {PID: 42, Command: "fake-reviewer " + r.ID}}
			case "output":
				if err := os.WriteFile(loopFile(r.ID, "review-r1-1.json"), []byte("partial"), 0600); err != nil {
					t.Fatal(err)
				}
			case "event":
				reviewEvent(r, "progress", nil)
			}
			stallTick(t, r.ID, now.Add(17*time.Minute), table)
			stallTick(t, r.ID, now.Add(31*time.Minute), nil)
			if stops != 1 || starts != 0 || len(stallEvents(t, r.ID, "stall_recovered")) != 1 {
				t.Fatal("progress did not cancel pending restart", stops, starts)
			}
			loopStopWaiter = func(*loopRun, string, map[int]jobsObservedProcess) error { return nil }
			r = stallTick(t, r.ID, now.Add(33*time.Minute), nil)
			if starts != 1 || r.State != loopChecking {
				t.Fatal("cancelled restart consumed retry", starts, r.State)
			}
		})
	}
}
