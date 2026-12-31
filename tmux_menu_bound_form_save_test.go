package main

import (
	"strings"
	"testing"
)

// An edit from the menu shows what `ptln boundary edit` warns of: the running sessions the
// boundaries are not kept from until they are restarted.
func TestBoundaryMenuEditShowsUncoveredSessions(t *testing.T) {
	m, f := boundMenu(t, 120, 38, "%1", fixGroups())
	f.printed = "boundary changed:\nFINANCE\n" + uncoveredHead + ":\n  \"notes\" (k1)  restart needed: /work/billing appeared after it was started\n  \"old codex\"  restart needed\nTo restart one: " + restartAdvice + ".\n"
	m = boundPress(m, "up", "enter", "e")
	m.bui.form.sel = len(m.bui.form.rows()) - 1
	m = boundPress(m, "enter")
	if m.bui.screen != bsDetail || !strings.Contains(m.bui.note, "Not kept from the boundaries until restarted: \"notes\" (k1)  restart needed: /work/billing appeared after it was started; \"old codex\"  restart needed") {
		t.Fatalf("after the edit: screen %v note %q", m.bui.screen, m.bui.note)
	}
	// From the list, the warning goes on the list's note.
	m, f = boundMenu(t, 120, 38, "%1", fixGroups())
	f.printed = uncoveredHead + ":\n  \"notes\"  restart needed\nTo restart one: x.\n"
	m = boundPress(m, "up", "e")
	m.bui.form.sel = len(m.bui.form.rows()) - 1
	if m = boundPress(m, "enter"); m.bui.screen != bsNone || !strings.Contains(m.note, "saved. Not kept from the boundaries until restarted: \"notes\"  restart needed") {
		t.Fatalf("from the list: %v %q", m.bui.screen, m.note)
	}
	if uncoveredIn("boundary changed:\nFINANCE\n") != "" {
		t.Fatal("a warning with nothing to warn of")
	}
}
