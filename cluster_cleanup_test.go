package main

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestWorkerCleanupWithoutWatcher(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now().Add(-2 * time.Hour)
	r := scratchRun(t, loopPRReady, now)
	dir, err := loopScratch(r)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an old record. The one-minute grace protects a starting loop.
	file := scratchRecords() + "/o" + scratchOwner(r) + ".json"
	var rec scratchRecord
	if err := readJobsJSON(file, &rec); err != nil || rec.Path != dir {
		t.Fatal("scratch record missing")
	}
	rec.Created = now
	if err := writeJobsJSON(file, rec); err != nil {
		t.Fatal(err)
	}
	lock, ok := claimSweep("sweepScratch")
	if !ok {
		t.Fatal("lock failed")
	}
	sweepScratch(time.Now())
	lock.Close()
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("concurrent deletion")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); workerCleanup(ctx) }()
	defer func() { cancel(); <-done }()
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("worker did not reclaim finished loop cache")
}
