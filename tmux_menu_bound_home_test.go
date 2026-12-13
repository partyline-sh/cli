package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The Boundaries screen (D) and the screens it opens, on the menu fixture plus a second boundary
// that allows no engine (blocked). Tab 1 started under rules since changed (restart to apply).

func homeGroups() []boundaryGroup {
	return append(fixGroups(), boundaryGroup{Name: "RESEARCH", Engines: []string{}, Models: []string{"local/qwen-*"}, Folders: []boundaryFolder{{Path: "/work/ml-notes"}}})
}

// homeMenu is the fixture's menu opened on the Boundaries screen.
func homeMenu(t *testing.T, w, h int) (menuModel, *fakeBound) {
	t.Helper()
	m, f := boundMenu(t, w, h, "%1", homeGroups())
	for i := range m.items {
		if m.items[i].paneID == "%1" {
			m.items[i].rulesTag = "old"
		}
	}
	m = m.openHome()
	return m, f
}

func TestBoundariesScreenGolden(t *testing.T) {
	screens := []struct {
		name string
		keys []string
	}{
		{"list", nil},
		{"detail", []string{"enter"}},
		{"detail-x", []string{"enter", "x"}},
		{"move", []string{"m"}},
		{"move-confirm", []string{"m", "enter"}},
		{"restart", []string{"R"}},
		{"edit", []string{"e"}},
	}
	for _, s := range screens {
		for _, size := range [][2]int{{80, 24}, {120, 38}, {60, 20}} {
			m, _ := homeMenu(t, size[0], size[1])
			m = boundPress(m, s.keys...)
			checkGolden(t, fmt.Sprintf("menu-bound-home-%s-%dx%d", s.name, size[0], size[1]), m)
		}
	}
}

func TestBoundariesListStatus(t *testing.T) {
	m, f := homeMenu(t, 120, 38)
	got := menuSnapshot(m)
	for _, want := range []string{"D Boundaries", "BOUNDARIES  2", "1 needs a restart · 1 blocked", "FINANCE", "restart 2", "RESEARCH", "blocked",
		"it allows no engine: nothing can start in it", "+ New boundary…", "NOT IN A BOUNDARY  4", "S O J L U D W switch screen · W web page", "W Web page ↗"} {
		if !strings.Contains(got, want) {
			t.Errorf("list lacks %q:\n%s", want, got)
		}
	}
	// Moving and opening do nothing to the sessions.
	m = boundPress(m, "down", "up", "enter", "esc")
	if m.bui.screen != bsList || m.bui.sel != 0 || len(f.calls) != 0 {
		t.Fatalf("back on the list: screen %v sel %d calls %v", m.bui.screen, m.bui.sel, f.calls)
	}
	// S asks for Sessions; esc closes.
	if nm, cmd := m.Update(screenKeyMsg("S")); nm.(menuModel).chrome.to != screenSessions || !isQuit(cmd) {
		t.Fatal("S did not switch")
	}
}

// m: the picker says what each session outside would do, ⏎ shows the plan, and nothing happens until
// ⏎ again; then the folder is declared and the plan done.
func TestBoundariesMoveIn(t *testing.T) {
	m, f := homeMenu(t, 120, 38)
	m = boundPress(m, "m")
	got := menuSnapshot(m)
	for _, want := range []string{"Move a session into  🔒 FINANCE", "✓ can run there", "✗ codex is not allowed", "✗ acme/standard is not on the list"} {
		if !strings.Contains(got, want) {
			t.Errorf("picker lacks %q:\n%s", want, got)
		}
	}
	m = boundPress(m, "enter")
	if m.bui.screen != bsConfirm || len(f.calls) != 0 {
		t.Fatalf("⏎ acted: %v", f.calls)
	}
	if back := boundPress(m, "esc"); back.bui.screen != bsMove {
		t.Fatalf("esc went to %v", back.bui.screen)
	}
	if m = boundPress(m, "enter"); len(f.calls) != 0 || m.bui.screen != bsConfirm {
		t.Fatalf("⏎⏎ acted: %v screen %v", f.calls, m.bui.screen)
	}
	m = boundPress(m, "y")
	if len(f.calls) == 0 || f.calls[0] != "declare /work/notes --to FINANCE" || m.bui.screen != bsList {
		t.Fatalf("⏎ y: %v screen %v", f.calls, m.bui.screen)
	}
}

// On a session: r, x and f say what they do, and do it on y only.
func TestBoundariesDetailSessionKeys(t *testing.T) {
	m, f := homeMenu(t, 120, 38)
	m = boundPress(m, "enter", "r")
	if len(f.calls) != 0 || !strings.Contains(m.bui.note, "y restarts 1: same conversation, on acme/secure-large") {
		t.Fatalf("r: %v %q", f.calls, m.bui.note)
	}
	f.rows = m.items // the fresh reading is what the screen shows
	if m = boundPress(m, "r"); len(f.calls) != 0 {
		t.Fatalf("r r: %v", f.calls)
	}
	m = boundPress(m, "y")
	if strings.Join(f.calls, "|") != "restart 1 on acme/secure-large" {
		t.Fatalf("r y: %v", f.calls)
	}
	f.calls = nil
	m = boundPress(m, "enter", "x")
	if len(f.calls) != 0 || !strings.Contains(m.bui.note, "y closes 1. It is in FINANCE because its folder is (/work/billing); f takes /work/billing out instead (frees 1)") {
		t.Fatalf("x: %v %q", f.calls, m.bui.note)
	}
	if n := boundPress(m, "up", "y"); len(f.calls) != 0 || n.bui.armed != "" {
		t.Fatalf("another key did not stand x down: %v", f.calls)
	}
	m = boundPress(m, "y")
	if strings.Join(f.calls, "|") != "close 1" {
		t.Fatalf("x y: %v", f.calls)
	}
	f.calls = nil
	m = boundPress(m, "enter", "f")
	if len(f.calls) != 0 || !strings.Contains(m.bui.note, "It is the last folder") {
		t.Fatalf("f: %v %q", f.calls, m.bui.note)
	}
	boundPress(m, "y")
	if strings.Join(f.calls, "|") != "rm /work/billing" {
		t.Fatalf("f y: %v", f.calls)
	}
}

// ⇧R lists what restarts to apply and what elsewhere; y does it.
func TestBoundariesRestartToApply(t *testing.T) {
	m, f := homeMenu(t, 120, 38)
	m = boundPress(m, "R")
	got := menuSnapshot(m)
	if m.bui.screen != bsRestart || !strings.Contains(got, "IN THE BOUNDARY") || !strings.Contains(got, "under its rules as they are now") || len(f.calls) != 0 {
		t.Fatalf("⇧R:\n%s", got)
	}
	f.rows = m.items
	if boundPress(m, "enter"); len(f.calls) != 0 {
		t.Fatalf("⏎ acted: %v", f.calls)
	}
	boundPress(m, "y")
	if strings.Join(f.calls, "|") != "restart 1 on acme/secure-large" {
		t.Fatalf("y: %v", f.calls)
	}
}

// The form's Folders: x marks one to be taken out on Save; Save says so and asks, y saves.
func TestBoundariesFormFolders(t *testing.T) {
	m, f := homeMenu(t, 120, 38)
	m = boundPress(m, "e", "down", "x")
	if got := menuSnapshot(m); !strings.Contains(got, "/work/billing   taken out on Save") || !strings.Contains(got, "saving takes /work/billing out") {
		t.Fatalf("marked:\n%s", got)
	}
	m.bui.form.sel = len(m.bui.form.rows()) - 1
	if m = boundPress(m, "enter"); len(f.calls) != 0 || !strings.HasPrefix(m.bui.note, "y saves the rules and takes /work/billing out") {
		t.Fatalf("⏎ on Save with a folder marked: %v %q", f.calls, m.bui.note)
	}
	boundPress(m, "y")
	if strings.Join(f.calls, "|") != "edit FINANCE name=FINANCE engines=claude,opencode models=acme/secure-* default=acme/secure-large|rm /work/billing" {
		t.Fatalf("save: %v", f.calls)
	}
}

// A launch the boundary refused is said with its way out; n opens a new session in the boundary.
func TestBoundaryRefusedLaunchWayOut(t *testing.T) {
	m, _ := boundMenu(t, 120, 38, "%2", fixGroups())
	m = m.noteRefused(dispatchDone{err: fmt.Errorf("start: %w", &boundaryRefusal{what: "codex", rule: "codex is not allowed in FINANCE (/work/billing)"}), dir: fixFolder + "/api", engine: "codex"})
	if !strings.Contains(m.note, "✗ not started  codex is not allowed in FINANCE (/work/billing). Nothing was started.\n  allowed there: claude, opencode on acme/secure-*   n start claude there instead   e edit FINANCE's rules") {
		t.Fatalf("note: %q", m.note)
	}
	checkGolden(t, "menu-bound-refused-launch-120x38", m)
	n := boundPress(m, "n")
	if n.bui.screen != bsNew {
		t.Fatalf("n opened %v", n.bui.screen)
	}
	if e := boundPress(m, "e"); e.bui.screen != bsForm {
		t.Fatalf("e opened %v", e.bui.screen)
	}
	if other := m.noteRefused(dispatchDone{err: errors.New("no"), dir: fixFolder}); other.bui.refused != m.bui.refused {
		t.Fatal("a plain error changed the refusal")
	}
}
