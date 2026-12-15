package main

import (
	"sync/atomic"
	"time"
)

// The watcher keeps the search index current in the background, so a search and the All
// sessions screen answer from an index that is already there. Nothing on screen waits for it:
// a run happens on its own goroutine, one at a time, for searchWatchBudget, resting as it goes
// (searchPacer) so that catching up on a large history never takes a whole core: a run used to
// take one for its two seconds, every few seconds, until everything was read.

const (
	searchWatchBudget = 2 * time.Second
	searchWatchIdle   = 30 * time.Second // between runs once everything is indexed
	searchWatchBehind = 4 * time.Second  // between runs while sessions are pending
	searchWatchWork   = 100 * time.Millisecond
	searchWatchRest   = 400 * time.Millisecond // after each searchWatchWork of reading
)

// searchPacer rests for rest after every work of time spent between its calls.
func searchPacer(work, rest time.Duration) func() {
	since := time.Now()
	return func() {
		if time.Since(since) >= work {
			time.Sleep(rest)
			since = time.Now()
		}
	}
}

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
	cov, ran, err := searchRunPaced(searchWatchBudget, false, searchPacer(searchWatchWork, searchWatchRest))
	gap := searchWatchIdle
	if err == nil && ran && (cov.Pending > 0 || cov.Unchecked > 0) {
		gap = searchWatchBehind
	}
	searchWatchNext.Store(time.Now().Add(gap).UnixNano())
}
