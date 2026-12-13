package traymenu

import (
	"flag"
	"os"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden")

func ptr(n int) *int { return &n }

// fixture is a machine with eleven sessions in three engines, two waiting (one inside a data
// boundary), and every section filled in.
func fixture(now time.Time) State {
	ago := func(d time.Duration) string { return now.Add(-d).UTC().Format(time.RFC3339) }
	return State{
		Version: "0.128.58", Update: "0.129.0",
		Sessions: []Session{
			{Tool: "claude", Tab: "inventory", Dir: "inventory", Pane: "%1", Status: "waiting", Since: ago(4 * time.Minute), Title: "Make the importer skip rows with no serial number\nand log them"},
			{Tool: "codex", Tab: "ledger", Dir: "ledger", Pane: "%2", Status: "waiting", Since: ago(2 * time.Hour), Title: "SECRET plan for the ledger", Bound: true},
			{Tool: "claude", Tab: "partyline", Dir: "partyline", Pane: "%3", Status: "active", Elapsed: "3m 10s"},
			{Tool: "opencode", Tab: "notes", Dir: "notes", Pane: "%4", Status: "active", Elapsed: "45s"},
			{Tool: "codex", Tab: "", Dir: "infra", Pane: "%5", Status: "active"},
			{Tool: "claude", Tab: "web", Dir: "web", Pane: "%6", Status: "idle"},
			{Tool: "claude", Tab: "docs", Dir: "docs", Pane: "%7", Status: "idle"},
			{Tool: "codex", Tab: "api", Dir: "api", Pane: "%8", Status: "idle"},
			{Tool: "claude", Tab: "mobile", Dir: "mobile", Pane: "%9", Status: "idle"},
			{Tool: "opencode", Tab: "scratch", Dir: "scratch", Pane: "%10", Status: "idle"},
			{Tool: "claude", Tab: "a very long tab title that goes on and on past the menu", Dir: "x", Pane: "%11", Status: "idle"},
		},
		Waiting:    2,
		Loops:      &Loops{NeedYou: 1, Running: 2},
		Limits:     []Limit{{Label: "Claude", Five: ptr(62), Week: ptr(41)}, {Label: "Codex", Week: ptr(88)}},
		Boundaries: &Boundaries{Count: 2, Restart: 1},
		Phone:      &Phone{Paired: 1, Relay: true},
		Web:        &Web{Running: true, Address: "127.0.0.1:57856"},
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := "testdata/" + name + ".golden"
	if *update {
		_ = os.MkdirAll("testdata", 0o755)
		_ = os.WriteFile(path, []byte(got), 0o644)
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (generate with -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s changed:\n%s", path, got)
	}
}

func TestMenuGolden(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	full := Build(fixture(now), now)
	golden(t, "menu-full", Render(full))
	golden(t, "menu-empty", Render(Build(State{Version: "dev"}, now)))
	if full.Badge != "2" || full.Summary != "11 open · 2 waiting on you" {
		t.Errorf("badge %q, summary %q", full.Badge, full.Summary)
	}
	// Every session is listed once in All sessions, waiting first.
	n := 0
	for _, r := range full.All {
		if r.Action != "" {
			n++
		}
	}
	if n != 11 || !strings.HasPrefix(full.All[0].Title, "Waiting on you (2)") {
		t.Errorf("All sessions lists %d, first %q", n, full.All[0].Title)
	}
	if full.Waiting[0].Action != "focus:%1" {
		t.Errorf("a waiting row acts %q", full.Waiting[0].Action)
	}
}

// Nothing of a session inside a data boundary is quoted: it says "waiting".
func TestBoundarySessionShowsNoText(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	text := Render(Build(fixture(now), now))
	if strings.Contains(text, "SECRET") {
		t.Fatalf("a boundary session's title is in the menu:\n%s", text)
	}
	if !strings.Contains(text, "codex · ledger — waiting, 2h") {
		t.Fatalf("the boundary session's row:\n%s", text)
	}
}

// Many sessions: the submenu is capped, and its last row sends you to the session manager.
func TestAllSessionsCapped(t *testing.T) {
	var s State
	for i := 0; i < 60; i++ {
		s.Sessions = append(s.Sessions, Session{Tool: "claude", Tab: "t", Pane: "%1", Status: "idle"})
	}
	m := Build(s, time.Now())
	if len(m.All) != MaxAll || m.All[MaxAll-1].Action != ActManager {
		t.Fatalf("%d rows, last %+v", len(m.All), m.All[len(m.All)-1])
	}
}

// The tray reads the watcher's snapshot when it changes, and without one asks `ptln state` no more
// often than every 30 seconds.
func TestPollerReadsOnChangeAndThrottlesTheCLI(t *testing.T) {
	var p Poller
	t0 := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	written := t0.Add(-time.Second)
	if got := p.Next(t0, written, true); got != ReadFile {
		t.Fatalf("a fresh snapshot: %v", got)
	}
	if got := p.Next(t0.Add(2*time.Second), written, true); got != Wait {
		t.Fatalf("an unchanged snapshot: %v", got)
	}
	if got := p.Next(t0.Add(4*time.Second), t0.Add(3*time.Second), true); got != ReadFile {
		t.Fatalf("a rewritten snapshot: %v", got)
	}
	// No snapshot, or one gone stale: the CLI, once per CLIEvery.
	late := t0.Add(time.Hour)
	if got := p.Next(late, time.Time{}, false); got != RunCLI {
		t.Fatalf("no snapshot: %v", got)
	}
	if got := p.Next(late.Add(10*time.Second), time.Time{}, false); got != Wait {
		t.Fatalf("asked the CLI again after 10 s: %v", got)
	}
	if got := p.Next(late.Add(CLIEvery), t0.Add(3*time.Second), true); got != RunCLI {
		t.Fatalf("a stale snapshot after %s: %v", CLIEvery, got)
	}
}

// A web page whose port another program holds says so, and how to choose another.
func TestWebRowSaysThePortIsTaken(t *testing.T) {
	m := Build(State{Web: &Web{Blocked: 57856}}, time.Now())
	if !strings.Contains(m.Web.Title, "port 57856 is taken by another program") || !strings.Contains(m.Web.Title, "ptln web --port") {
		t.Fatalf("web row %q", m.Web.Title)
	}
}
