package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

// A run's terminal state is published before its supervisor exits and releases the job lock.
// Starting again in that gap waits for the finishing supervisor instead of reporting busy;
// a lock held while a run is still in progress is still busy at once.
func TestJobsStartAfterFinish(t *testing.T) {
	f := newJobsRunnerFixture(t, jobsRunnerSuccess)
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	first, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	first = jobsRunnerWait(t, f.r, first.ID)
	if first.State != jobs.Succeeded {
		t.Fatalf("%+v", first)
	}
	// Stand in for a supervisor still closing up: hold the job lock, release it shortly.
	key := filepath.Base(filepath.Dir(f.r.store.Dir(f.d.ID(), "unused")))
	lock, err := os.OpenFile(filepath.Join(f.r.base(), "locks", key+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	jobsTestOK(t, err)
	defer lock.Close()
	// Wait for the first run's own supervisor to exit, then take the lock ourselves.
	jobsTestOK(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX))
	// A cancelled caller must not wait for the finishing supervisor's entire grace period.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err = f.r.Start(ctx, f.d, jobs.StartOptions{})
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled start while supervisor finishes: %v", err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		_ = unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	}()
	started := time.Now()
	second, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	if err != nil {
		t.Fatalf("start after a finished run: %v", err)
	}
	if time.Since(started) < 250*time.Millisecond {
		t.Fatal("start did not wait for the finishing supervisor's lock")
	}
	jobsRunnerWait(t, f.r, second.ID)

	// A run that is still in progress keeps the job busy without waiting.
	busy := newJobsRunnerFixture(t, "cat >/dev/null\nsleep 5\n")
	jobsTestOK(t, busy.r.approvals.Approve(busy.d))
	running, err := busy.r.Start(context.Background(), busy.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	defer busy.r.Stop(context.Background(), running.ID)
	started = time.Now()
	if _, err := busy.r.Start(context.Background(), busy.d, jobs.StartOptions{}); !errors.Is(err, jobs.ErrBusy) {
		t.Fatalf("second start while running: %v", err)
	}
	if time.Since(started) > time.Second {
		t.Fatal("busy while running should not wait")
	}
}
