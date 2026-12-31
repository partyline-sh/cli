package main

import (
	"strings"
	"testing"
	"time"
)

// A loop's rounds and ordinary state changes queue nothing; its failure queues one message that
// alerts once.
func TestLoopFailureQueuesOneAlert(t *testing.T) {
	o, _, alerts := pushAlertFixture(t)
	r := testLoopRun(t, t.TempDir())
	for round := 1; round <= 3; round++ {
		r.Round = round
		for _, state := range []string{loopChecking, loopBuilding} {
			if err := r.set(state, "round", "ready", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n, err := o.Backlog(); err != nil || n != 0 {
		t.Fatal("ordinary rounds queued messages", n, err)
	}
	if n := alerts(); n != 0 {
		t.Fatal("ordinary rounds alerted", n)
	}
	if err := r.set(loopFailed, "3 rounds without passing", "failed", nil); err != nil {
		t.Fatal(err)
	}
	// The same state saved again is not a new failure.
	if err := r.set(loopFailed, "3 rounds without passing", "failed", nil); err != nil {
		t.Fatal(err)
	}
	if n, err := o.Backlog(); err != nil || n != 1 {
		t.Fatal("one failure must queue one message", n, err)
	}
	if n := alerts(); n != 1 {
		t.Fatal("failure alerts", n)
	}
	if n := alerts(); n != 1 {
		t.Fatal("the failure alerted again", n)
	}
	m := loopAlertMessage(r, "failed", time.Now().UTC())
	if m.Title != "CSV export: failed" || m.Conversation != "loops" || !strings.Contains(m.Text, "3 rounds without passing") || m.Validate() != nil {
		t.Fatalf("%+v", m)
	}
	long := &loopRun{ID: "abcdef", Note: strings.Repeat("é", 2000)}
	if m = loopAlertMessage(long, "failed", time.Now()); m.Validate() != nil || len(m.Text) > 1000 {
		t.Fatal("a long note must be cut on a character", len(m.Text), m.Validate())
	}
}

// Which state changes are for the person: the ones that wait for them, a failure and the end.
func TestLoopNeedsPersonStates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reset := time.Now().Add(time.Hour)
	for _, tt := range []struct {
		askMe             bool
		prev, state, kind string
		until             time.Time
		want              string
	}{
		{false, loopChecking, loopFailed, "failed", time.Time{}, "failed"},
		{false, loopFailed, loopFailed, "failed", time.Time{}, ""},
		{false, loopChecking, loopPaused, "paused", time.Time{}, "paused, waiting for you"},
		{false, loopChecking, loopPaused, "paused", reset, ""}, // resumes by itself
		{true, loopBatchRev, loopAwaiting, "batch_reviewed", time.Time{}, "waiting for your approval"},
		{false, loopBatchRev, loopAwaiting, "batch_reviewed", time.Time{}, ""}, // the loop decides
		{true, loopChecking, loopAwaitYou, "disputed", time.Time{}, "waiting for your decision"},
		{true, loopAwaitYou, loopAwaitYou, "decided", time.Time{}, ""}, // the next finding of the same wait
		{false, loopChecking, loopAwaitYou, "disputed", time.Time{}, ""},
		{false, loopChecking, loopPRReady, "passed", time.Time{}, "finished and ready"},
		{false, loopBuilding, loopPRReady, "batch_stopped", time.Time{}, ""},
		{false, loopChecking, loopStopped, "stopped", time.Time{}, ""},
		{false, loopChecking, loopBuilding, "round", time.Time{}, ""},
		{false, loopBuilding, loopChecking, "ready", time.Time{}, ""},
		{true, loopAwaiting, loopBaseline, "approved", time.Time{}, ""},
		{true, loopAwaiting, loopRevising, "rejected", time.Time{}, ""},
	} {
		if err := saveSettings(loopSettings{AskMe: tt.askMe}); err != nil {
			t.Fatal(err)
		}
		r := &loopRun{ID: "abcdef", State: tt.state, PausedUntil: tt.until}
		if got := loopNeedsPerson(r, tt.prev, tt.kind); got != tt.want {
			t.Errorf("%s -> %s (%s, ask me %v): %q, want %q", tt.prev, tt.state, tt.kind, tt.askMe, got, tt.want)
		}
	}
}
