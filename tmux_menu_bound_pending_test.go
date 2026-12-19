package main

import "testing"

// A pending x (close needs x twice) is stood down by every other key, the boundary screens' keys
// included: x, then a screen opened and left, then x must arm again, not close.
func TestBoundaryScreensStandDownAPendingClose(t *testing.T) {
	rowOf := func(m menuModel, match func(tmuxMenuItem) bool) int {
		for i, it := range m.items {
			if match(it) {
				return i
			}
		}
		t.Fatal("no such row")
		return -1
	}
	session := func(it tmuxMenuItem) bool { return it.paneID == "%2" } // in no boundary: B opens the picker
	head := func(it tmuxMenuItem) bool { return it.head != nil }
	for _, keys := range [][]string{
		{"A", "esc"},                                 // ⇧A: the new boundary form
		{"B", "esc"},                                 // B: the picker
		{"enter", "esc"}, {"n", "esc"}, {"e", "esc"}, // a boundary's row: its screen, a new session, the form
	} {
		m, _ := boundMenu(t, 120, 38, "%2", fixGroups())
		if m = boundPress(m, "x"); m.armed < 0 {
			t.Fatal("x did not arm")
		}
		// Back to Sessions, onto the row the key acts on, without a key that would stand it down.
		m.tab, m.sel = 0, rowOf(m, session)
		if keys[0] != "A" && keys[0] != "B" {
			m.sel = rowOf(m, head)
		}
		m = boundPress(m, keys...)
		if m.armed != -1 {
			t.Errorf("x, %v left the close armed", keys)
		}
		m.tab, m.sel = 0, rowOf(m, session)
		if m = boundPress(m, "x"); m.after != nil {
			t.Errorf("x, %v, x closed a session", keys)
		}
	}
}
