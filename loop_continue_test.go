package main

import (
	"os"
	"testing"
	"time"
)

// Continue ends a model-limit wait early, from any surface, and does nothing to other runs.
func TestContinueEndsALimitWait(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := waitingRun(t, loopChecking)
	if gateCanContinue(r) || remoteLoopActionAllowed(r, "resume") {
		t.Fatal("a checking run with no limit wait offered Continue")
	}
	if err := loopContinueRun(r.ID, "test"); err == nil {
		t.Fatal("Continue on a run with nothing to continue did not refuse")
	}

	done := make(chan bool, 1)
	go func() { done <- waitReviewerReset(r, time.Now().Add(time.Hour)) }()
	deadline := time.Now().Add(5 * time.Second)
	for !loopWaitingReset(r) {
		if time.Now().After(deadline) {
			t.Fatal("the wait never marked the run as holding for a reset")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !gateCanContinue(r) || !remoteLoopActionAllowed(r, "resume") {
		t.Fatal("a run holding for a reset did not offer Continue")
	}
	if err := recordReviewerLimit("claude:opus:medium", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := loopContinueRun(r.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if until, _ := reviewerLimited("claude:opus:medium", time.Now()); !until.IsZero() {
		t.Fatal("Continue kept the recorded limit, so the retry would skip the model again")
	}
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("the wait ended as a stop, not a retry")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Continue did not end the wait")
	}
	if loopWaitingReset(r) {
		t.Fatal("the waiting marker outlived the wait")
	}
	if _, err := os.Stat(loopFile(r.ID, continueNowFile)); err == nil {
		t.Fatal("the continue request was not consumed")
	}
}

// The board stops showing a reset once the wait is over, even though the old event remains.
func TestResetIndicatorClearsAfterContinue(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := waitingRun(t, loopChecking)
	reset := time.Now().Add(time.Hour).UTC()
	reviewEvent(r, "reviewers_waiting", map[string]any{"round": "r1-", "reset": reset})
	var row tabRow
	if tabIndicators(&row, r, time.Now()); row.Reset.IsZero() {
		t.Fatal("a pending wait did not show its reset")
	}
	reviewEvent(r, "continued", map[string]any{"reset": reset})
	row = tabRow{}
	if tabIndicators(&row, r, time.Now()); !row.Reset.IsZero() {
		t.Fatal("the old reset still showed after Continue")
	}
}
