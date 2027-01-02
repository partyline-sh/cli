package main

import (
	"strings"
	"testing"
	"time"
)

// What main's newer paths owe the boundary, checked where they meet this branch's rules: the
// opencode reader on the phone, the loop alert in the mailbox, and the backlog's own session.

// An opencode session named on its command line may have been started in another folder. Its
// conversation is read for the phone only when the folder the store records for it is outside
// every boundary, wherever the pane runs.
func TestOpencodePhoneReadAsksTheSessionsOwnFolder(t *testing.T) {
	inside, outside := offFixture(t)
	freshTranscriptCache(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	declareBoundaries(t, boundary{Path: inside, Engines: []string{"claude"}, Models: []string{"*"}}) // the file lives under the new HOME
	start := time.Now().Add(-time.Minute)
	stmts := append([]string{}, ocSchemaV2...)
	stmts = append(stmts,
		ocSession("session_v2", "ses_in", "", inside, start.Add(-time.Hour), false),
		ocMessage("ses_in", "msg_in", "user", 1, map[string]any{"text": "text from inside the boundary"}),
		ocSession("session_v2", "ses_out", "", outside, start.Add(-time.Hour), false),
		ocMessage("ses_out", "msg_out", "user", 1, map[string]any{"text": "text from outside"}))
	sqliteFixture(t, opencodeDB(home), stmts...)
	read := func(id string) (*transcriptState, string) {
		agent := &detectedAgent{engine: "opencode", process: agentProcess{pid: -1, started: start, argv: []string{"opencode", "--session", id}}}
		return opencodeAgentState(agent)
	}
	if state, reason := read("ses_in"); state != nil || !strings.Contains(reason, "boundary") {
		t.Fatalf("a session started inside the boundary was read: %+v %q", state, reason)
	}
	if state, reason := read("ses_out"); state == nil || ocTexts(state.entries) != "user:text from outside" {
		t.Fatalf("a session outside every boundary: %+v %q", state, reason)
	}
	// A session the store records no folder for is not read while a boundary is declared.
	sqliteFixture(t, opencodeDB(home), ocSession("session_v2", "ses_nowhere", "", "", start.Add(-time.Hour), false),
		ocMessage("ses_nowhere", "msg_n", "user", 1, map[string]any{"text": "no folder"}))
	if state, _ := read("ses_nowhere"); state != nil {
		t.Fatalf("a session with no recorded folder was read: %+v", state)
	}
}

// A loop's alert carries its title and note, so a loop in a boundary queues nothing for the
// phone; one outside queues its message with its repository as the origin, which the seal decides
// again.
func TestLoopAlertIsWithheldForABoundaryRepository(t *testing.T) {
	o, _, _ := pushAlertFixture(t)
	inside, outside := resolveDir(initRepo(t)), resolveDir(initRepo(t))
	declareBoundaries(t, boundary{Path: inside, Engines: []string{"claude"}, Models: []string{"*"}})
	in := testLoopRun(t, inside)
	if err := in.set(loopFailed, "secret plan did not pass", "failed", nil); err != nil {
		t.Fatal(err)
	}
	if n, err := o.Backlog(); err != nil || n != 0 {
		t.Fatal("a loop in a boundary queued its alert", n, err)
	}
	out := testLoopRun(t, outside)
	if err := out.set(loopFailed, "3 rounds without passing", "failed", nil); err != nil {
		t.Fatal(err)
	}
	if n, err := o.Backlog(); err != nil || n != 1 {
		t.Fatal("a loop outside every boundary must queue one alert", n, err)
	}
	if m := loopAlertMessage(out, "failed", time.Now().UTC()); m.Origin != outside {
		t.Fatalf("the alert's origin is %q, want its repository %q", m.Origin, outside)
	}
}

// The backlog opens a session only to start a loop, and loops are not started in a boundary: no
// tab is opened, and the item says why.
func TestBacklogOwnSessionAsksTheBoundary(t *testing.T) {
	e := newAutoEnv(t)
	tm := newOwnTmux(t)
	it := e.brief("Rotate widget cache")
	sessionAlive = func(loopSession) bool { return false }
	if out, err := backlogRun("auto", "on", "--repo", e.repo, "--own-session", "claude"); err != nil {
		t.Fatalf("auto on --own-session: %q %v", out, err)
	}
	declareBoundaries(t, boundary{Path: e.repo, Engines: []string{"claude"}, Models: []string{"*"}, DefaultModel: "acme/large"})
	tm.screen(ownScreens["claude"]["idle"])
	e.tick()
	held := ownItem(t, it.ID)
	if tabs := tm.ran("new-window"); len(tabs) != 0 || held.Opened != nil {
		t.Fatalf("a session was opened for a loop in a boundary: tabs %v, item %+v", tabs, held)
	}
	if !strings.Contains(held.Reason, "loops are not available in a boundary") {
		t.Fatalf("the item does not say why: %+v", held)
	}
	if typed := tm.ran("send-keys"); len(typed) != 0 {
		t.Fatalf("typed into a pane: %v", typed)
	}
}
