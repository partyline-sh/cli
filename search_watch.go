package main

import (
	"sync/atomic"
	"time"
)

// The watcher keeps the search index current in the background, so a search and the All
// sessions screen answer from an index that is already there. Nothing on screen waits for it:
// a run happens on its own goroutine, one at a time, for searchWatchBudget.

const (
	searchWatchBudget = 2 * time.Second
	searchWatchIdle   = 30 * time.Second // between runs once everything is indexed
	searchWatchBehind = 4 * time.Second  // between runs while sessions are pending
)

var (
	searchWatchBusy atomic.Bool
	searchWatchNext atomic.Int64 // unix nanoseconds before which no run starts
)

func searchWatchTick() {
	now := time.Now()
	if now.UnixNano() < searchWatchNext.Load() || !searchWatchBusy.CompareAndSwap(false, true) {
		return
	}
	go searchWatchRun()
}

// searchWatchRun is one background run, and when the next one may start.
func searchWatchRun() {
	defer searchWatchBusy.Store(false)
	cov, ran, err := searchRun(searchWatchBudget, false)
	gap := searchWatchIdle
	if err == nil && ran && (cov.Pending > 0 || cov.Unchecked > 0) {
		gap = searchWatchBehind
	}
	searchWatchNext.Store(time.Now().Add(gap).UnixNano())
}
