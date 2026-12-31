package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

// loopStallAfter bounds inactivity only when no Partyline worker is alive. A quiet
// check or engine may legitimately run longer than this while its process lives.
const loopStallAfter = 15 * time.Minute

var loopWatchLast time.Time

const loopStallFile = "stall-watch.json"

type loopStallWatch struct {
	Key     string           `json:"key"`
	Last    time.Time        `json:"last_progress"`
	Events  int              `json:"events"`
	Sizes   map[string]int64 `json:"sizes"`
	Retried bool             `json:"retried"`
}

func loopWatchedPhase(r *loopRun) string {
	switch r.State {
	case loopBaseline, loopBatchRev, loopScopeRev:
		return r.State
	case loopChecking:
		if loopHasReviewPhase(r) {
			return "review"
		}
		return loopChecking
	case loopBuilding:
		if builderDriven(r) {
			return loopBuilding
		}
	}
	// Revising always belongs to the session in today's state machine, including
	// queued steps of approved batches. Batch membership does not imply ownership.
	return ""
}

// loopsWatch is driven by the existing watcher, independently of any engine.
func loopsWatch(now time.Time) {
	if !loopWatchLast.IsZero() && now.Sub(loopWatchLast) >= 0 && now.Sub(loopWatchLast) < time.Minute {
		return
	}
	var watched []*loopRun
	for _, r := range loopRuns() {
		if loopWatchedPhase(r) != "" {
			watched = append(watched, r)
		}
	}
	if len(watched) == 0 {
		return
	}
	table, err := loopWatchProcesses()
	if err != nil {
		return
	} // failure to inspect processes is not evidence of absence
	loopWatchLast = now
	for _, r := range watched {
		_ = withRunLock(r.ID, func(cur *loopRun) error { return loopWatchRun(cur, now, table) })
	}
}

func loopWatchRun(r *loopRun, now time.Time, table map[int]jobsObservedProcess) error {
	phase := loopWatchedPhase(r)
	if phase == "" {
		return nil
	}
	events, err := loopEvents(r.ID)
	if err != nil {
		return err
	}
	// A pause and explicit resume start a new occurrence even at the same round.
	// Same-state builder restarts and progress events keep the retry budget.
	transitions, previous := 0, ""
	for _, e := range events {
		if e.State != "" && e.State != previous {
			transitions++
			previous = e.State
		}
	}
	key := fmt.Sprintf("%s/%d/%d/%d", phase, r.Round, r.Revision, transitions)
	var w loopStallWatch
	readLoopJSON(r.ID, loopStallFile, &w)
	before := w
	sizes := loopPhaseSizes(r, phase)
	progress := false
	if w.Key != key {
		w = loopStallWatch{Key: key, Last: r.Created, Events: len(events), Sizes: sizes}
		for _, e := range events {
			if e.At.After(w.Last) {
				w.Last = e.At
			}
		}
		// Existing loops can predate the watchdog. Their output's timestamp is the
		// most recent available evidence until sizes can be compared across ticks.
		for path := range sizes {
			if st, err := os.Stat(path); err == nil && st.ModTime().After(w.Last) {
				w.Last = st.ModTime()
			}
		}
		if w.Last.IsZero() {
			w.Last = now
		}
	} else if len(events) > w.Events || loopOutputGrew(w.Sizes, sizes) {
		w.Last = now
		progress = true
	}
	// Detection and restart attempts are separate durable events. A crash or a
	// failed waiter stop leaves detection pending, without spending the retry.
	pending := false
	for _, e := range events {
		if e.Data["watch_key"] != key {
			continue
		}
		if e.Type == "stalled" {
			pending = true
		}
		if e.Type == "stall_restart_attempted" {
			w.Retried, pending = true, false
		}
		if e.Type == "stall_recovered" {
			pending = false
		}
	}
	if loopPhaseAliveAt(r, phase, table, now) {
		w.Last = now
		progress = true
	}
	w.Events, w.Sizes = len(events), sizes
	if pending && progress {
		if err := r.save(loopEvent{Type: "stall_recovered", Data: map[string]any{"watch_key": key}}); err != nil {
			return err
		}
		w.Events++
		writeLoopJSON(r.ID, loopStallFile, w)
		return nil
	}
	if !pending && now.Sub(w.Last) < loopStallAfter {
		if !reflect.DeepEqual(before, w) {
			writeLoopJSON(r.ID, loopStallFile, w)
		}
		return nil
	}
	note := fmt.Sprintf("%s: no %s process and no events or output for %.0f minutes", phase, loopPhaseWorker(phase), loopStallAfter.Minutes())
	if !pending {
		if err := r.save(loopEvent{Type: "stalled", Note: note, Data: map[string]any{"phase": phase, "watch_key": key}}); err != nil {
			return err
		}
		// Our detection is not worker progress if stopping its waiter fails.
		w.Events++
		writeLoopJSON(r.ID, loopStallFile, w)
	}
	// Review controllers wait for contractor records; a dead reviewer can leave
	// its controller alive. End that waiter before restarting the phase.
	if err := loopStopWaiter(r, phase, table); err != nil {
		return err
	}
	if w.Retried {
		if err := r.set(loopFailed, note, "failed", map[string]any{"reason": "stalled"}); err != nil {
			return err
		}
		if r.Batch != "" {
			batchStepFailed(r)
		}
		return loopPost(r.ID, note+". The loop failed after its one stall restart; the checkout and evidence are retained.")
	}
	if err := r.save(loopEvent{Type: "stall_restart_attempted", Note: note, Data: map[string]any{"watch_key": key}}); err != nil {
		return err
	}
	w.Retried, w.Last = true, now
	// Save the retry before launching: a launch failure must not grant unlimited retries.
	writeLoopJSON(r.ID, loopStallFile, w)
	err = loopRestartStalled(r, phase, note)
	// Restart events and newly created output belong to the start of the retry,
	// not fresh progress on its next observation.
	if events, readErr := loopEvents(r.ID); readErr == nil {
		w.Events = len(events)
	}
	w.Sizes = loopPhaseSizes(r, phase)
	writeLoopJSON(r.ID, loopStallFile, w)
	return err
}

func loopOutputGrew(before, after map[string]int64) bool {
	for path, size := range after {
		if size > before[path] {
			return true
		}
	}
	return false
}

func loopPhaseWorker(phase string) string {
	switch phase {
	case loopBuilding:
		return "builder"
	case "review", loopBatchRev, loopScopeRev:
		return "reviewer"
	default:
		return "check"
	}
}

func loopPhaseSizes(r *loopRun, phase string) map[string]int64 {
	paths := []string{}
	switch phase {
	case loopBuilding:
		paths = append(paths, builderFile(r.ID, r.Builds, "report.md"), contractorLog(r.Builder))
	case loopBaseline, loopChecking:
		n := r.Round
		if phase == loopBaseline {
			n = 0
		}
		paths = append(paths, loopFile(r.ID, fmt.Sprintf("checks-%d.log", n)), loopFile(r.ID, fmt.Sprintf("round-%d.log", n)))
	default:
		for _, prefix := range loopReviewPrefixes(r, phase) {
			matches, _ := filepath.Glob(loopFile(r.ID, "review-"+prefix+"*"))
			paths = append(paths, matches...)
		}
		for _, c := range loadContractors() {
			if c.Loop == r.ID && loopPhaseReviewer(r, phase, c) {
				paths = append(paths, contractorLog(c.ID), loopFile(r.ID, "review-"+c.ID+".result.json"))
			}
		}
		if phase == loopBatchRev {
			paths = append(paths, loopFile(r.ID, "batch-review.log"))
		}
		if phase == loopScopeRev {
			paths = append(paths, loopFile(r.ID, "scope-review.log"))
		}
	}
	sizes := map[string]int64{}
	for _, path := range paths {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			sizes[path] = st.Size()
		}
	}
	return sizes
}

func loopReviewPhasePrefix(r *loopRun, phase string) string {
	switch phase {
	case loopBatchRev:
		return fmt.Sprintf("b%d-", r.Revision)
	case loopScopeRev:
		return fmt.Sprintf("s%d-", r.Revision)
	default:
		return fmt.Sprintf("r%d-", r.Round)
	}
}

func loopRestartStalled(r *loopRun, phase, note string) error {
	switch phase {
	case loopBuilding:
		task := fmt.Sprintf("Build %d stopped before it finished. The work it did is in the checkout. Continue the step and report.", r.Builds)
		failed := !r.BuilderStopped && r.Revision == r.BuildRevision
		if !failed {
			task = revisedTask(r.Builds)
		}
		return builderAgainLocked(r, r.Builds, failed, false, note, task)
	case loopBaseline:
		return spawnRound(r.ID, 0)
	case loopChecking, "review":
		if phase == "review" {
			r.CheckPhase = "review"
			r.ReviewRestart++
			if err := r.save(loopEvent{Type: "review_restarted"}); err != nil {
				return err
			}
		}
		return spawnRound(r.ID, r.Round)
	case loopBatchRev:
		r.ReviewRestart++
		if err := r.save(loopEvent{Type: "review_restarted"}); err != nil {
			return err
		}
		return spawnBatchReview(r.ID)
	case loopScopeRev:
		r.ReviewRestart++
		if err := r.save(loopEvent{Type: "review_restarted"}); err != nil {
			return err
		}
		return spawnScopeReview(r.ID)
	}
	return nil
}
