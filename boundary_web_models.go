package main

import (
	"sync"
	"time"
)

// The engines' model lists for the page. Listing runs the engine's own command (a few seconds,
// eng.ListModels), so an answer is kept for bwModelsFor, and requests that arrive while one ask
// runs wait for it instead of starting their own.

// bwModelsFor is how long a list is kept.
var bwModelsFor = 3 * time.Minute

type bwModelAsk struct {
	done chan struct{}
	list []string
	at   time.Time
}

var (
	bwModelsMu sync.Mutex
	bwModels   = map[string]*bwModelAsk{}
)

// bwListModels is acts.models(engine), kept and shared.
func bwListModels(acts *boundaryActs, engine string) []string {
	return bwReadModels(acts, engine, false)
}

// An explicit retry refreshes only a completed empty lookup. Concurrent requests still share work.
func bwReadModels(acts *boundaryActs, engine string, retryEmpty bool) []string {
	bwModelsMu.Lock()
	a := bwModels[engine]
	if a == nil || isClosed(a.done) && (time.Since(a.at) > bwModelsFor || retryEmpty && len(a.list) == 0) {
		a = &bwModelAsk{done: make(chan struct{})}
		bwModels[engine] = a
		bwModelsMu.Unlock()
		a.list = acts.models(engine)
		a.at = time.Now()
		close(a.done)
		return a.list
	}
	bwModelsMu.Unlock()
	<-a.done
	return a.list
}

func isClosed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// bwForgetModels drops every kept list; a test starts from none.
func bwForgetModels() {
	bwModelsMu.Lock()
	bwModels = map[string]*bwModelAsk{}
	bwModelsMu.Unlock()
}
