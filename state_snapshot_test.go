package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stubMenuItems counts how often the slow path reads the tmux server.
func stubMenuItems(t *testing.T, items []tmuxMenuItem) func() int {
	t.Helper()
	var n atomic.Int64 // the watcher's snapshot writer counts on its own goroutine
	prev := stateMenuItems
	t.Cleanup(func() { stateMenuItems = prev })
	stateMenuItems = func([]aiSession) []tmuxMenuItem { n.Add(1); return items }
	return func() int { return int(n.Load()) }
}

// `ptln state` prints the watcher's snapshot while it is fresh, reading nothing else; with none, or
// one too old, it works the state out once itself.
func TestStateReadsTheWatchersSnapshot(t *testing.T) {
	newUsageFixture(t)
	reads := stubMenuItems(t, []tmuxMenuItem{{paneID: "%1", engine: "claude", label: "computed", dir: "/work"}})
	snap := machineState{Version: "snap", Sessions: []sessionState{{Tool: "claude", Tab: "from-the-watcher"}}}
	if err := writeStateSnapshot(snap); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(stateSnapshotPath())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot: %v %v", err, info)
	}
	out := string(stateOutput())
	if reads() != 0 || !strings.Contains(out, "from-the-watcher") {
		t.Fatalf("fresh snapshot: %d slow reads, printed %s", reads(), out)
	}
	old := time.Now().Add(-2 * stateSnapshotFresh)
	if err := os.Chtimes(stateSnapshotPath(), old, old); err != nil {
		t.Fatal(err)
	}
	out = string(stateOutput())
	if reads() != 1 || !strings.Contains(out, "computed") {
		t.Fatalf("stale snapshot: %d slow reads, printed %s", reads(), out)
	}
}

// The watcher writes the snapshot on its own schedule, whole (never half a file).
func TestStateWatchWritesTheSnapshot(t *testing.T) {
	newUsageFixture(t)
	stubMenuItems(t, []tmuxMenuItem{{paneID: "%1", engine: "codex", label: "one", dir: "/work"}})
	fastStateWatch(t, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { stateWatch(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		b, err := os.ReadFile(stateSnapshotPath())
		if err != nil {
			continue
		}
		var ms machineState
		if json.Unmarshal(b, &ms) != nil {
			t.Fatalf("a snapshot that is not whole JSON: %q", b)
		}
		if len(ms.Sessions) == 1 && ms.Sessions[0].Tab == "one" && ms.At != "" {
			return
		}
	}
	t.Fatal("no snapshot written")
}

// Without Partyline's tmux server, a session inside a data boundary, or one whose folder cannot be
// placed, carries no title either.
func TestStateFallbackWithholdsBoundaryTitles(t *testing.T) {
	newUsageFixture(t)
	stubMenuItems(t, nil)
	prevLive, prevIn := stateLiveSessions, stateInBoundary
	t.Cleanup(func() { stateLiveSessions, stateInBoundary = prevLive, prevIn })
	stateLiveSessions = func() []aiSession {
		return []aiSession{
			{ID: "a", Tool: "claude", Cwd: "/work/open", Title: "an open title", Live: true, Status: "waiting"},
			{ID: "b", Tool: "codex", Cwd: "/work/ledger", Title: "SECRET ledger plan", Live: true, Status: "active"},
			{ID: "c", Tool: "codex", Title: "NOWHERE plan", Live: true},
		}
	}
	stateInBoundary = func(dir string) bool { return dir == "/work/ledger" }
	ms := currentMachineState()
	b, _ := json.Marshal(ms)
	if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), "NOWHERE") || !strings.Contains(string(b), "an open title") {
		t.Fatalf("state = %s", b)
	}
	if !ms.Sessions[1].Bound {
		t.Fatalf("the boundary session is not marked: %+v", ms.Sessions[1])
	}
}

// The web page counts as running only when the listener on the recorded port proves it wrote the
// record, as `ptln web` checks; a live pid is not enough.
func TestStateWebUsesTheIdentityCheck(t *testing.T) {
	newUsageFixture(t)
	stubMenuItems(t, nil)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	b, _ := json.Marshal(localPageRecord{PID: os.Getpid(), Port: port, Secret: strings.Repeat("cd", 32)})
	if err := os.MkdirAll(usageDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPageRecordPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	ms := currentMachineState()
	if ms.Web == nil || ms.Web.Running {
		t.Fatalf("a record whose port does not prove itself counts as running: %+v", ms.Web)
	}
	webSetBlocked(57999)
	if ms := currentMachineState(); ms.Web == nil || ms.Web.Blocked != 57999 {
		t.Fatalf("a taken port is not reported: %+v", ms.Web)
	}
}

// fastStateWatch makes the snapshot writer look every 10 ms, work a change out at once, and work
// the state out unasked every refresh.
func fastStateWatch(t *testing.T, refresh time.Duration) {
	t.Helper()
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-state-watch-unused")
	poll, gap, every := stateSnapshotPoll, stateSnapshotMinGap, stateSnapshotRefresh
	t.Cleanup(func() { stateSnapshotPoll, stateSnapshotMinGap, stateSnapshotRefresh = poll, gap, every })
	stateSnapshotPoll, stateSnapshotMinGap, stateSnapshotRefresh = 10*time.Millisecond, 0, refresh
}

// The watcher works the state out again only when something it shows changed: with nothing
// changed, never; with a session's history written, or a file of Partyline's own it shows, once.
func TestStateWatchRecomputesOnlyOnChange(t *testing.T) {
	newUsageFixture(t)
	history := filepath.Join(t.TempDir(), "s1.jsonl")
	if err := os.WriteFile(history, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reads := stubMenuItems(t, []tmuxMenuItem{{paneID: "%1", engine: "claude", sessKey: "s1", label: "one", dir: "/work"}})
	prevLive := stateLiveSessions
	t.Cleanup(func() { stateLiveSessions = prevLive })
	stateLiveSessions = func() []aiSession {
		return []aiSession{{ID: "s1", Tool: "claude", storePath: history, LastActive: time.Now().Add(-time.Hour)}}
	}
	fastStateWatch(t, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { stateWatch(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitReads := func(want int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); reads() < want && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		}
		time.Sleep(150 * time.Millisecond) // fifteen more looks
		if reads() != want {
			t.Fatalf("the state was worked out %d times, want %d", reads(), want)
		}
	}
	waitReads(1) // the first, and nothing since: nothing changed
	f, err := os.OpenFile(history, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{}\n") // a longer file, whatever the disk's mtime resolution
	_ = f.Close()
	waitReads(2)
	if err := os.WriteFile(rateLimitNotePath(), []byte(`{"note":"limited"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	waitReads(3)
}
