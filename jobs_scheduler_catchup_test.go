package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// A run that holds the lock makes every due slot missed, each naming that run. Once the lock is
// released, the latest of those slots runs once if it is still inside the catchup window and no
// later slot is due; the older ones stay missed.
func TestJobsSchedulerCatchupAfterRelease(t *testing.T) {
	started := func(h []jobs.Run) []jobs.Run {
		var out []jobs.Run
		for _, r := range h {
			if r.State != jobs.Missed {
				out = append(out, r)
			}
		}
		return out
	}
	block := func(t *testing.T) (*schedulerFixture, jobs.Run) {
		f := newSchedulerFixture(t, "0 * * * *", "UTC") // hourly; catchup is the default 6h
		f.step(t, f.now)
		holder, err := f.runner.Start(context.Background(), f.def, jobs.StartOptions{})
		jobsTestOK(t, err)
		f.runner.Leftover = []jobs.Process{{PID: 123}}
		holder, err = f.runner.Stop(context.Background(), holder.ID)
		jobsTestOK(t, err)
		f.step(t, f.now.Add(2*time.Hour+31*time.Minute)) // 09:30: 07:00, 08:00, 09:00 due
		missed := 0
		for _, r := range f.history(t) {
			if r.State == jobs.Missed {
				missed++
				if !strings.Contains(r.Reason, holder.ID) || !strings.Contains(r.Reason, "ptln jobs accept "+holder.ID) {
					t.Fatalf("reason: %q", r.Reason)
				}
			}
		}
		if missed != 3 {
			t.Fatalf("missed=%d", missed)
		}
		return f, holder
	}

	t.Run("latest missed slot runs once", func(t *testing.T) {
		f, holder := block(t)
		_, err := f.runner.Accept(holder.ID)
		jobsTestOK(t, err)
		f.step(t, f.now.Add(10*time.Minute))
		f.step(t, f.now.Add(10*time.Minute))
		runs := started(f.history(t))
		if len(runs) != 2 || runs[0].Slot != jobsSlot(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)) {
			t.Fatalf("runs: %+v", runs)
		}
	})
	t.Run("later slot due runs instead", func(t *testing.T) {
		f, holder := block(t)
		_, err := f.runner.Accept(holder.ID)
		jobsTestOK(t, err)
		f.step(t, f.now.Add(time.Hour)) // 10:00 due
		runs := started(f.history(t))
		if len(runs) != 2 || runs[0].Slot != jobsSlot(time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)) {
			t.Fatalf("runs: %+v", runs)
		}
	})
	t.Run("outside catchup window", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC") // daily: no later slot before the window ends
		f.step(t, f.now)
		holder, err := f.runner.Start(context.Background(), f.def, jobs.StartOptions{})
		jobsTestOK(t, err)
		f.runner.Leftover = []jobs.Process{{PID: 123}}
		holder, err = f.runner.Stop(context.Background(), holder.ID)
		jobsTestOK(t, err)
		f.step(t, f.now.Add(time.Minute)) // 07:00 missed to the lock
		_, err = f.runner.Accept(holder.ID)
		jobsTestOK(t, err)
		f.step(t, f.now.Add(7*time.Hour))
		if runs := started(f.history(t)); len(runs) != 1 {
			t.Fatalf("runs: %+v", runs)
		}
	})
}
