package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A destructive key twice, a key held down, keys pasted, and ⏎ ⏎ through a picker: none of them
// does anything. Only y, typed after the prompt has been up, does.

// confirmCases is each destructive key of the menu, with the keys that reach it and what doing it
// records.
func confirmCases(t *testing.T) []struct {
	name       string
	open       func() (menuModel, *fakeBound)
	arm, calls string
} {
	detail := func() (menuModel, *fakeBound) {
		m, f := boundMenu(t, 120, 38, "%1", fixGroups())
		return boundPress(m, "up", "enter"), f
	}
	return []struct {
		name       string
		open       func() (menuModel, *fakeBound)
		arm, calls string
	}{
		{"x closes a session", detail, "x", "close 1"},
		{"f takes a folder out", detail, "f", "rm /work/billing"},
		{"d removes a boundary", detail, "d", "rm --boundary FINANCE"},
		{"r restarts a session", detail, "r", "restart 1"},
	}
}

func TestConfirmDoubleTapDoesNothing(t *testing.T) {
	for _, c := range confirmCases(t) {
		m, f := c.open()
		boundPress(m, c.arm, c.arm)
		if len(f.calls) != 0 {
			t.Errorf("%s: %s %s did %v", c.name, c.arm, c.arm, f.calls)
		}
	}
	// The Sessions list's own: x closes the highlighted session, Q quits everything.
	for _, k := range []string{"x", "Q"} {
		m, calls := testMenu(t, "%2")
		m, _ = menuPress(m, k)
		m, _ = menuPress(m, k)
		runAfter(m)
		if len(calls.picked) != 0 {
			t.Errorf("%s %s picked %v", k, k, calls.picked)
		}
	}
	// ⏎ in the move picker shows the plan; ⏎ again does not do it.
	m, f := boundMenu(t, 120, 38, "%2", fixGroups())
	if m = boundPress(m, "B", "enter", "enter", "enter"); len(f.calls) != 0 || m.bui.screen != bsConfirm {
		t.Errorf("⏎ ⏎ ⏎ through B did %v", f.calls)
	}
}

func TestConfirmHeldKeyDoesNothing(t *testing.T) {
	held := func(m menuModel, k string, n int) menuModel {
		for range n {
			nm, cmd := m.Update(tea.KeyPressMsg{Code: []rune(k)[0], Text: k, IsRepeat: true})
			m = runBoundCmd(nm.(menuModel), cmd)
		}
		return m
	}
	for _, c := range confirmCases(t) {
		m, f := c.open()
		m = boundPress(m, c.arm)
		held(m, c.arm, 20)
		held(m, menuConfirmKey, 20)
		if len(f.calls) != 0 {
			t.Errorf("%s: held keys did %v", c.name, f.calls)
		}
	}
}

// Keys that arrive together (a paste the terminal did not bracket) and a bracketed paste.
func TestConfirmPasteDoesNothing(t *testing.T) {
	was := menuNow
	t.Cleanup(func() { menuNow = was })
	for _, c := range confirmCases(t) {
		m, f := c.open()
		menuNow = keysAt(2 * time.Millisecond)
		boundPress(m, c.arm, menuConfirmKey, menuConfirmKey, menuConfirmKey)
		menuNow = keysAt(time.Second)
		if len(f.calls) != 0 {
			t.Errorf("%s: pasted %s%s did %v", c.name, c.arm, menuConfirmKey, f.calls)
		}
		m = boundPress(m, c.arm)
		nm, _ := m.Update(tea.PasteMsg{Content: "yyy"})
		if m = boundPress(nm.(menuModel), menuConfirmKey); len(f.calls) != 0 {
			t.Errorf("%s: a bracketed paste then y did %v", c.name, f.calls)
		}
	}
	// A y too soon after the prompt leaves it up, and says so; a y later does it.
	m, f := confirmCases(t)[0].open()
	menuNow = keysAt(100 * time.Millisecond)
	m = boundPress(m, "x", menuConfirmKey)
	if len(f.calls) != 0 || m.bui.armed != "x" || !strings.Contains(m.bui.note, "too soon") {
		t.Fatalf("y 100ms after x: %v armed %q note %q", f.calls, m.bui.armed, m.bui.note)
	}
	menuNow = keysAt(time.Second)
	if boundPress(m, menuConfirmKey); strings.Join(f.calls, "|") != "close 1" {
		t.Fatalf("y later: %v", f.calls)
	}
	// The same on the Sessions list.
	ms, calls := testMenu(t, "%2")
	menuNow = keysAt(2 * time.Millisecond)
	ms, _ = menuPress(ms, "x")
	ms, _ = menuPress(ms, menuConfirmKey)
	runAfter(ms)
	if len(calls.picked) != 0 {
		t.Fatalf("pasted xy on Sessions picked %v", calls.picked)
	}
}
