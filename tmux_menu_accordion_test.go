package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// subsMenu is the task-box fixture with a working session that has handed work off (two
// subagents and a loop's builder), and a session in a boundary whose subagent is not named.
func subsMenu(t *testing.T, w, h int, extra ...int) (menuModel, *fakeDispatch) {
	t.Helper()
	m, f, _ := dispatchMenu(t, w, h, extra...)
	for i, it := range m.items {
		switch it.paneID {
		case "%2":
			m.items[i].activity = "Running: go test ./internal/auth/... -run TestLogin -count=1"
			m.items[i].subs = []menuSub{
				{kind: "subagent", desc: "Audit the token flow", state: "working"},
				{kind: "subagent", desc: "Find every caller of the login handler", state: "working"},
				{kind: "builder", desc: "acme-api · step 2 of 5", state: "working"},
				{kind: "subagent", desc: "Finished earlier", state: "done"},
			}
		case "%3":
			m.items[i].subs = genericSubs([]menuSub{{kind: "subagent", desc: "never shown", state: "working"}})
		}
	}
	return m, f
}

// → on a session with handed-off work lists it, ← closes it, s does either; the counts are of
// what is still working, and the session's own row keeps its own state. On a row with nothing
// handed off the arrows move, as they always have.
func TestSubagentAccordion(t *testing.T) {
	m, _ := subsMenu(t, 144, 45)
	closed := menuSnapshot(m)
	for _, want := range []string{"▸ 2 subagents · 1 builder working", "▸ 1 subagent working", "⠋ working 37s · Running: go test ./internal"} {
		if !strings.Contains(closed, want) {
			t.Fatalf("no %q:\n%s", want, closed)
		}
	}
	if strings.Contains(closed, "Audit the token flow") || strings.Contains(closed, "Finished earlier") {
		t.Fatalf("a closed group lists its work:\n%s", closed)
	}
	sel := m.sel
	m, _ = menuPress(m, "right")
	open := menuSnapshot(m)
	for _, want := range []string{"▾ 2 subagents · 1 builder working", "subagent  Audit the token flow  working", "subagent  Find every caller of the login handler  working", "builder   acme-api · step 2 of 5  working", "← close"} {
		if !strings.Contains(open, want) {
			t.Fatalf("no %q:\n%s", want, open)
		}
	}
	if m.sel != sel || strings.Contains(open, "Finished earlier") || !strings.Contains(open, "⠋ working 37s · Running: go test") {
		t.Fatalf("opening moved the selection, listed finished work or changed the row:\n%s", open)
	}
	if again, _ := menuPress(m, "right"); again.sel == sel {
		t.Error("→ on an open group does not move on")
	}
	if m, _ = menuPress(m, "left"); m.sel != sel || menuSnapshot(m) != closed {
		t.Errorf("← did not close it:\n%s", menuSnapshot(m))
	}
	if up, _ := menuPress(m, "left"); up.sel == sel {
		t.Error("← on a closed group does not move on")
	}
	m, _ = menuPress(m, menuSubsKey)
	if !m.subOpen["%2"] {
		t.Error("s did not open it")
	}
	if m, _ = menuPress(m, menuSubsKey); m.subOpen["%2"] {
		t.Error("s did not close it")
	}
	// A session in a boundary: its work is counted and its state shown, and nothing is named.
	m, _ = menuPress(m, "down")
	m, _ = menuPress(m, "right")
	if got := menuSnapshot(m); !m.subOpen["%3"] || !strings.Contains(got, "▾ 1 subagent working") || strings.Contains(got, "never shown") {
		t.Errorf("the boundary session's group:\n%s", got)
	}
	// A click on the line does what → and ← do; a click on a row selects it; one on the box opens
	// the form.
	m, _ = subsMenu(t, 120, 38)
	lines := strings.Split(menuSnapshot(m), "\n")
	at := func(text string) int {
		for y, line := range lines {
			if strings.Contains(line, text) {
				return y
			}
		}
		t.Fatalf("no line with %q", text)
		return -1
	}
	click := func(m menuModel, y int) menuModel {
		nm, _ := m.Update(tea.MouseClickMsg{X: 10, Y: y, Button: tea.MouseLeft})
		return nm.(menuModel)
	}
	if m = click(m, at("▸ 2 subagents")); !m.subOpen["%2"] {
		t.Error("a click did not open the group")
	}
	if m = click(m, at("▸ 2 subagents")); m.subOpen["%2"] {
		t.Error("a second click did not close it")
	}
	if m = click(m, at("acme api")); m.items[m.sel].paneID != "%1" {
		t.Errorf("a click on a row selected %q", m.items[m.sel].paneID)
	}
	if m = click(m, at("a task for a new session")); !m.disp.focus {
		t.Error("a click on the box did not open the form")
	}
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Error("the mouse is not asked for")
	}
}

// Lines of handed-off work come out of the rows to spare: an open group that does not fit ends in
// a count, and a list that fills its window shows none and loses no row.
func TestSubagentLinesNeverCostARow(t *testing.T) {
	m, _ := subsMenu(t, 80, 24)
	m, _ = menuPress(m, "right")
	got := menuSnapshot(m)
	for _, want := range []string{"1  acme api", "2  acme web", "3  notes", "4  a session who", "▾ 2 subagents · 1 builder working", "d new task"} {
		if !strings.Contains(strings.ReplaceAll(got, "   ", "  "), want) {
			t.Errorf("80x24: no %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "more\n") && !strings.Contains(got, "… ") {
		t.Errorf("80x24 cut the list:\n%s", got)
	}
	full, _ := subsMenu(t, 80, 24, 12)
	if got := menuSnapshot(full); strings.Contains(got, "subagent") || strings.Count(got, "extra ") < 8 {
		t.Errorf("a full window gave a row to handed-off work:\n%s", got)
	}
}

// The Sessions screen with the three additions, at the sizes the menu's other screens are kept
// at: a working session saying what it is doing, its handed-off work open, and the new-session
// form open over it with a task typed; and the same screen at rest.
func TestMenuSessionsV2Golden(t *testing.T) {
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
		rest, _ := subsMenu(t, size[0], size[1])
		busy, _ := menuPress(rest, "right")
		busy = typeText(formPress(busy, menuDispatchKey), "add tests for the login handler")
		for name, m := range map[string]menuModel{"rest": rest, "typing": busy} {
			got := menuSnapshot(m)
			golden := fmt.Sprintf("testdata/menu-sessions-v2-%s-%dx%d.golden", name, size[0], size[1])
			if *updateLoopsTab {
				_ = os.WriteFile(golden, []byte(got), 0o644)
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (generate with -update-loops-tab)", err)
			}
			if got != string(want) {
				t.Errorf("%s changed:\n%s", golden, got)
			}
			if n := strings.Count(got, "\n") + 1; n != size[1] {
				t.Errorf("%s: %d rows", golden, n)
			}
			for _, label := range []string{"acme api", "acme web", "notes", "a session w"} {
				if size[0] > 60 && name == "rest" && !strings.Contains(got, label) {
					t.Errorf("%s lost the row %q", golden, label)
				}
			}
		}
	}
}

// A click stands a pending confirm down, as any key but its own does: x, a click, x arms again.
func TestClickStandsAPendingCloseDown(t *testing.T) {
	m, _ := subsMenu(t, 120, 38)
	lines := strings.Split(menuSnapshot(m), "\n")
	for y, line := range lines {
		if !strings.Contains(line, "▸ 2 subagents") && !strings.Contains(line, "acme api") {
			continue
		}
		armed, _ := menuPress(m, "x")
		if armed.armed < 0 {
			t.Fatal("x did not arm")
		}
		nm, _ := armed.Update(tea.MouseClickMsg{X: 10, Y: y, Button: tea.MouseLeft})
		after := nm.(menuModel)
		if after.armed != -1 {
			t.Errorf("a click on %q left the close armed", strings.TrimSpace(line))
		}
		if again, cmd := menuPress(after, "x"); cmd != nil || again.armed < 0 {
			t.Errorf("x, a click, x closed the session")
		}
	}
}

// The mouse is asked for only while a session on the list has handed-off work to open: with
// none, the terminal's own text selection works in the menu as it always did, with the new-task
// box and with its form open.
func TestMouseAskedForOnlyWithHandedOffWork(t *testing.T) {
	plain, _, _ := dispatchMenu(t, 120, 38)
	if plain.View().MouseMode != tea.MouseModeNone {
		t.Error("the task box alone asks for the mouse")
	}
	typing := formPress(plain, menuDispatchKey)
	if typing.View().MouseMode != tea.MouseModeNone {
		t.Error("the open form asks for the mouse")
	}
	with, _ := subsMenu(t, 120, 38)
	if with.View().MouseMode != tea.MouseModeCellMotion {
		t.Error("handed-off work is on the list and cannot be clicked")
	}
	commands, _ := menuPress(with, "tab")
	if commands.View().MouseMode != tea.MouseModeNone {
		t.Error("Commands asks for the mouse")
	}
}

// When a boundary changes, nothing the last scan named stays on the rows until the next one.
func TestBoundaryChangeDropsNamedActivity(t *testing.T) {
	m, _ := boundMenu(t, 120, 38, "%2", fixGroups())
	for i := range m.items {
		if m.items[i].paneID == "%2" {
			m.items[i].status, m.items[i].activity = "active", "Running: cat secrets.env"
			m.items[i].subs = []menuSub{{kind: "subagent", desc: "Audit the token flow", state: "working"}}
		}
	}
	if got := menuSnapshot(m); !strings.Contains(got, "Running: cat secrets.env") {
		t.Fatalf("the fixture shows no activity:\n%s", got)
	}
	nm, _ := m.Update(boundDone{note: "folder added", groups: fixGroups()})
	m = nm.(menuModel)
	m, _ = menuPress(m, "right")
	if got := menuSnapshot(m); strings.Contains(got, "secrets.env") || strings.Contains(got, "Audit the token flow") || !strings.Contains(got, "1 subagent working") {
		t.Errorf("a named activity or description outlived the change:\n%s", got)
	}
}
