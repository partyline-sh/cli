package main

import (
	"os"
	"strings"
	"testing"
)

// ⇧R on a boundary's screen lists only the sessions that need a restart for THIS boundary, marks
// the ones working now, and restarts nothing until ⏎; esc goes back having done nothing.
func TestBoundaryRestartAsksAndKeepsToItsBoundary(t *testing.T) {
	m, f := boundMenu(t, 120, 38, "%1", fixGroups())
	for i := range m.items {
		switch m.items[i].paneID {
		case "%3": // needs a restart, for another boundary only
			m.items[i].stale, m.items[i].staleFor = true, []string{"name:Other"}
		case "%5":
			m.items[i].status, m.items[i].nativeID = "active", "cccccccc-2222-3333-4444-555555555555"
		}
	}
	m = boundPress(m, "up", "enter", "R")
	got := menuSnapshot(m)
	if m.bui.screen != bsRestart || len(f.calls) != 0 {
		t.Fatalf("⇧R acted or did not ask: screen %v calls %v", m.bui.screen, f.calls)
	}
	if !strings.Contains(got, "old codex") || strings.Contains(got, "work above") || !strings.Contains(got, workingNow) || !strings.Contains(got, "a restart ends the turn in progress") {
		t.Fatalf("the confirmation:\n%s", got)
	}
	if back := boundPress(m, "esc"); back.bui.screen != bsDetail || len(f.calls) != 0 {
		t.Fatalf("esc: screen %v calls %v", back.bui.screen, f.calls)
	}
	f.rows = m.items // what a fresh reading finds: the same sessions, so the plan stands
	m = boundPress(m, "y")
	// Tab 1 is in the boundary with no record of its rules: restarted to check, with tab 5.
	if strings.Join(f.calls, "|") != "restart 1 on acme/secure-large|restart 5 on acme/standard" {
		t.Fatalf("⏎ restarted %v", f.calls)
	}
}

// B's confirmation marks a session that is working now: restarting or closing it ends its turn.
func TestBoundaryConfirmMarksWorkingSessions(t *testing.T) {
	m, _ := boundMenu(t, 120, 38, "%2", fixGroups())
	for i := range m.items {
		if m.items[i].paneID == "%1" {
			m.items[i].status = "active"
		}
	}
	got := menuSnapshot(boundPress(m, "B", "enter"))
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "billing api") && !strings.Contains(line, workingNow) {
			t.Fatalf("the working session is not marked:\n%s", got)
		}
		if strings.Contains(line, "notes") && strings.Contains(line, workingNow) {
			t.Fatalf("a session not working is marked:\n%s", got)
		}
	}
}

// A session started with one boundary's folders blocked needs its restart for the other boundary
// only; one started with no block needs it for both; one whose paths cannot be worked out is
// marked unknown, not put under a boundary.
func TestBoundaryStaleGroupsNamesTheBoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, b, work := resolveDir(t.TempDir()), resolveDir(t.TempDir()), resolveDir(t.TempDir())
	declareBoundaries(t, boundary{Path: a, Label: "A", Engines: []string{"claude"}, Models: []string{"*"}},
		boundary{Path: b, Label: "B", Engines: []string{"claude"}, Models: []string{"*"}})
	groups := loadBoundaries().groups
	s := runningSession{pane: "%9", spec: Spec{Argv: []string{"claude"}, Dir: work}, cover: encodeCover([]string{a, indexKept(), mcpKept()})}
	if got := staleGroups(s, groups, map[string][]string{}); strings.Join(got, ",") != b {
		t.Errorf("blocked from A only: %v", got)
	}
	// The search index is no boundary's: it is named apart, after the boundaries.
	s.cover = ""
	if got := staleGroups(s, groups, map[string][]string{}); strings.Join(got, ",") != a+","+b+","+staleIndex {
		t.Errorf("no block: %v", got)
	}
	// The file cut off and its last-good list gone: what is kept from a session is unknown.
	if err := os.WriteFile(boundariesPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(boundariesListPath())
	if got := staleGroups(s, groups, map[string][]string{}); strings.Join(got, ",") != staleUnknown {
		t.Errorf("paths unknown: %v", got)
	}
}
