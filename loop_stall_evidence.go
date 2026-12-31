package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Legacy runs have no CheckPhase. Recover it only from this round's evidence.
func loopHasReviewPhase(r *loopRun) bool {
	if r.CheckPhase != "" {
		return r.CheckPhase == "review"
	}
	events, _ := loopEvents(r.ID)
	for _, e := range events {
		if e.Type == "phase_done" && e.Data["phase"] == "review_snapshot" && fmt.Sprint(e.Data["round"]) == fmt.Sprint(r.Round) {
			return true
		}
	}
	return false
}

func loopReviewPrefixes(r *loopRun, phase string) []string {
	prefixes := []string{loopReviewPhasePrefix(r, phase)}
	if phase == "review" {
		prefixes = append(prefixes, fmt.Sprintf("a%d-", r.Round))
	}
	return prefixes
}

func loopPhaseReviewer(r *loopRun, phase string, c *contractor) bool {
	if c.Role != "reviewer" {
		return false
	}
	for _, prefix := range loopReviewPrefixes(r, phase) {
		if strings.HasPrefix(c.Title, "review "+prefix) {
			return true
		}
	}
	return false
}

func loopReviewWaiting(r *loopRun, phase string, table map[int]jobsObservedProcess, now time.Time) bool {
	data, err := os.ReadFile(loopFile(r.ID, waitingResetFile))
	if err != nil {
		return false
	}
	reset, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data)))
	if err != nil || !reset.After(now) {
		return false
	}
	for _, p := range table {
		if loopController(r, phase, p) {
			return true
		}
	}
	return false
}
