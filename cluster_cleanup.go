package main

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// The interactive watcher and the service can share a profile. A second sweep
// skips a busy pass instead of racing removal or waiting behind a large cache.
func claimSweep(name string) (*os.File, bool) {
	f, err := os.OpenFile(filepath.Join(stateDir(), name+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, false
	}
	return f, true
}

func workerCleanup(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	trees := worktreeSweeper()
	for {
		if ctx.Err() != nil {
			return
		}
		sweepScratch(time.Now())
		trees()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
