package main

import (
	"strings"
	"testing"
)

// The keys of the Sessions list with a boundary declared: B on a session opens the picker (or
// says why not, for a session already in one), ⇧A opens the form, and ⏎, n and e on a boundary's
// row open its screen, its new-session screen and the form. n, ⏎ and e on a session row keep
// what they did; ⇧N is still "new AI session". Esc on every screen goes back.
func TestBoundaryListKeys(t *testing.T) {
	m, _ := boundMenu(t, 120, 38, "%2", fixGroups())
	if got := boundPress(m, "B"); got.bui.screen != bsPicker || got.bui.sess.paneID != "%2" {
		t.Fatalf("B on a session: screen %v sess %q", got.bui.screen, got.bui.sess.paneID)
	}
	m1, _ := boundMenu(t, 120, 38, "%1", fixGroups())
	if got := boundPress(m1, "B"); got.bui.screen != bsNone || !strings.Contains(got.note, "already in FINANCE") {
		t.Fatalf("B on a session in a boundary: %v %q", got.bui.screen, got.note)
	}
	if got := boundPress(m, "A"); got.bui.screen != bsForm || got.bui.form.edit != nil {
		t.Fatalf("⇧A: %v", got.bui.screen)
	}
	head, _ := boundMenu(t, 120, 38, "%1", fixGroups())
	head = boundPress(head, "up")
	if head.items[head.sel].head == nil {
		t.Fatalf("up from the boundary's first session is not its row: %q", head.items[head.sel].label)
	}
	for key, want := range map[string]boundScreen{"enter": bsDetail, "n": bsNew, "e": bsForm} {
		got := boundPress(head, key)
		if got.bui.screen != want || got.after != nil {
			t.Errorf("%s on the boundary's row: screen %v, after set %v", key, got.bui.screen, got.after != nil)
		}
		if back := boundPress(got, "esc"); back.bui.screen != bsNone || back.items[back.sel].head == nil {
			t.Errorf("esc from %s did not go back to the row", key)
		}
	}
	if got := boundPress(head, "e"); got.bui.form.name != "FINANCE" || strings.Join(got.bui.form.engines, ",") != "claude,opencode" {
		t.Errorf("e did not fill the form: %+v", got.bui.form)
	}
	// On a session row n is still the command (new session), and ⇧N still new AI session.
	for _, key := range []string{"n", "N", "enter"} {
		got := boundPress(m, key)
		if got.bui.screen != bsNone || got.after == nil {
			t.Errorf("%s on a session row: screen %v, picked %v", key, got.bui.screen, got.after != nil)
		}
	}
	// A command that acts on the highlighted session does nothing on a boundary's row: it would
	// act on the session last previewed. Others (a new session, the chat) still run.
	for _, key := range []string{"x", "|", "-", "[", "\\", "w", "g", "r"} {
		if got := boundPress(head, key, key); got.armed != -1 || got.after != nil || !strings.Contains(got.note, "boundary's row") {
			t.Errorf("%s twice on a boundary's row: armed %d, picked %v, note %q", key, got.armed, got.after != nil, got.note)
		}
	}
	if got := boundPress(head, "c"); got.after == nil {
		t.Error("c (chat) on a boundary's row did nothing")
	}
}

// The confirmation acts through the declare, restart and close it was given, in that order;
// l leaves the sessions elsewhere for later; a refusal acts on nothing.
func TestBoundaryConfirmActs(t *testing.T) {
	m, f := boundMenu(t, 120, 38, "%2", fixGroups())
	got := boundPress(m, "B", "enter", "y")
	want := "declare /work/notes --to FINANCE|restart 2 on acme/secure-small|restart 1 on acme/secure-large|restart 3 on acme/standard|close 4"
	if strings.Join(f.calls, "|") != want || got.bui.screen != bsNone || !strings.Contains(got.note, "/work/notes is now in FINANCE. 1 restarted, 1 closed, 2 elsewhere restarted, 1 elsewhere still need a restart") {
		t.Fatalf("⏎:\n%s\nnote %q", strings.Join(f.calls, "|"), got.note)
	}
	m, f = boundMenu(t, 120, 38, "%2", fixGroups())
	got = boundPress(m, "B", "enter", "l")
	if strings.Join(f.calls, "|") != "declare /work/notes --to FINANCE|restart 2 on acme/secure-small|close 4" || !strings.Contains(got.note, "3 elsewhere still need a restart") {
		t.Fatalf("l:\n%s\n%q", strings.Join(f.calls, "|"), got.note)
	}
	m, f = boundMenu(t, 120, 38, "%3", fixGroups())
	got = boundPress(m, "B", "enter", "enter", "l")
	if len(f.calls) != 0 || got.bui.screen != bsConfirm || got.bui.plan.refuse == "" {
		t.Fatalf("a refused plan acted: %v", f.calls)
	}
	// A declare that fails changes nothing else, and says so.
	m, f = boundMenu(t, 120, 38, "%2", fixGroups())
	f.failOn = "declare"
	got = boundPress(m, "B", "enter", "y")
	if len(f.calls) != 1 || !strings.HasPrefix(got.note, "nothing changed: refused by the test") {
		t.Fatalf("a failed declare: %v %q", f.calls, got.note)
	}
	// A restart that fails is named; the rest still run.
	m, f = boundMenu(t, 120, 38, "%2", fixGroups())
	f.failOn = "restart 3"
	got = boundPress(m, "B", "enter", "y")
	if !strings.Contains(got.note, "Not done: tab 3: refused by the test") || !strings.Contains(strings.Join(f.calls, "|"), "close 4") {
		t.Fatalf("a failed restart: %v %q", f.calls, got.note)
	}
}

// The form: a name typed, an engine ticked (its listed models appear), a model ticked, a pattern
// typed, the default chosen, then Save through the command's function. A form that the command
// refuses stays open with the reason.
func TestBoundaryFormSaves(t *testing.T) {
	m, f := boundMenu(t, 120, 38, "%2", fixGroups())
	m = boundPress(m, "A")
	m = typeText(m, "Payroll")
	m = boundPress(m, "down", "down", "down", "down", "down", "space") // past Folders' add row, to opencode
	if offers := m.bui.form.offers["opencode"]; len(offers) != 3 {
		t.Fatalf("opencode's models were not listed: %v", offers)
	}
	at := func(kind, value string) int {
		for i, r := range m.bui.form.rows() {
			if r.kind == kind && r.value == value {
				return i
			}
		}
		t.Fatalf("no %s row %q", kind, value)
		return 0
	}
	m.bui.form.sel = at("model", "acme/secure-small")
	m = boundPress(m, "space")
	m.bui.form.sel = at("pattern", "")
	m = typeText(m, "acme/team-*")
	m = boundPress(m, "enter")
	m.bui.form.sel = at("default", "")
	m = boundPress(m, "space")
	m.bui.form.sel = at("save", "")
	m = boundPress(m, "enter")
	if strings.Join(f.calls, "|") != "new Payroll engines=opencode models=acme/secure-small,acme/team-* default=acme/secure-small" || m.bui.screen != bsNone || !strings.Contains(m.note, "Boundary Payroll saved") {
		t.Fatalf("save: %v, screen %v, note %q", f.calls, m.bui.screen, m.note)
	}
	// A pattern that is not one is refused on the row.
	m, _ = boundMenu(t, 120, 38, "%2", fixGroups())
	m = boundPress(m, "A")
	for i, r := range m.bui.form.rows() {
		if r.kind == "pattern" {
			m.bui.form.sel = i
		}
	}
	m = typeText(m, "bad pattern")
	m = boundPress(m, "enter")
	if !strings.Contains(m.bui.note, "is not a model pattern") || len(m.bui.form.models) != 0 {
		t.Fatalf("a bad pattern: %q %v", m.bui.note, m.bui.form.models)
	}
	// A refused save keeps the form and says why.
	m, f = boundMenu(t, 120, 38, "%2", fixGroups())
	f.failOn = "new"
	m = boundPress(m, "A")
	m.bui.form.sel = len(m.bui.form.rows()) - 1
	m = boundPress(m, "enter")
	if m.bui.screen != bsForm || m.bui.note != "refused by the test" {
		t.Fatalf("a refused save: %v %q", m.bui.screen, m.bui.note)
	}
	// From the picker, a new boundary goes on to the confirmation for the session.
	m, f = boundMenu(t, 120, 38, "%2", fixGroups())
	m = boundPress(m, "B", "down", "enter")
	if m.bui.screen != bsForm || m.bui.back != bsPicker {
		t.Fatalf("+ New boundary: %v", m.bui.screen)
	}
	f.groups = append(fixGroups(), boundaryGroup{Name: "Notes", Engines: []string{"claude"}, Models: []string{"acme/*"}})
	m = typeText(m, "Notes")
	m.bui.form.sel = len(m.bui.form.rows()) - 1
	m = boundPress(m, "enter")
	if m.bui.screen != bsConfirm || m.bui.group != "name:Notes" || m.bui.plan.refuse != "" {
		t.Fatalf("after saving from the picker: %v %q %q", m.bui.screen, m.bui.group, m.bui.plan.refuse)
	}
}

// The boundary's screen: x (close a session), f (take its folder out) and d arm, y does it
// through close and rm, and the key again only arms again; R restarts the sessions waiting for one; the new-session screen
// starts what was chosen after the menu closes.
func TestBoundaryDetailAndNewSession(t *testing.T) {
	open := func() (menuModel, *fakeBound) {
		m, f := boundMenu(t, 120, 38, "%1", fixGroups())
		return boundPress(m, "up", "enter"), f
	}
	m, f := open()
	m = boundPress(m, "x")
	if len(f.calls) != 0 || !strings.Contains(m.bui.note, "y closes 1. It is in FINANCE because its folder is (/work/billing)") {
		t.Fatalf("one x: %v %q", f.calls, m.bui.note)
	}
	if m = boundPress(m, "down", "y"); len(f.calls) != 0 {
		t.Fatal("x, another key, y closed the session")
	}
	if m = boundPress(m, "x", "x"); len(f.calls) != 0 {
		t.Fatal("x x closed the session")
	}
	if m = boundPress(m, "y"); strings.Join(f.calls, "|") != "close 1" || m.bui.screen != bsNone {
		t.Fatalf("x y: %v %v", f.calls, m.bui.screen)
	}
	m, f = open()
	m = boundPress(m, "f")
	if len(f.calls) != 0 || !strings.Contains(m.bui.note, "y takes /work/billing out of FINANCE") || !strings.Contains(m.bui.note, "last folder") {
		t.Fatalf("one f: %v %q", f.calls, m.bui.note)
	}
	if m = boundPress(m, "f"); len(f.calls) != 0 {
		t.Fatalf("f f: %v", f.calls)
	}
	m = boundPress(m, "y")
	if strings.Join(f.calls, "|") != "rm /work/billing" || m.bui.screen != bsNone || m.note != "folder removed: /work/billing" {
		t.Fatalf("f y: %v %v %q", f.calls, m.bui.screen, m.note)
	}
	m, f = open()
	if m = boundPress(m, "d", "d"); len(f.calls) != 0 {
		t.Fatalf("d d: %v", f.calls)
	}
	m = boundPress(m, "y")
	if strings.Join(f.calls, "|") != "rm --boundary FINANCE" {
		t.Fatalf("d y: %v", f.calls)
	}
	m, f = open()
	m = boundPress(m, "R", "y")
	// Tab 1 records no rules (started before they were recorded): restarted to check; tab 5 has no
	// conversation id: left.
	if strings.Join(f.calls, "|") != "restart 1 on acme/secure-large" || !strings.Contains(m.note, "1 restarted, 0 closed, 1 elsewhere still need a restart") {
		t.Fatalf("R: %v %q", f.calls, m.note)
	}

	m, f = open()
	m = boundPress(m, "n", "tab", "down", "enter")
	if m.after == nil {
		t.Fatal("⏎ on the new-session screen did not close the menu to start it")
	}
	runAfter(m)
	if strings.Join(f.calls, "|") != "start /work/billing opencode " {
		t.Fatalf("started %v", f.calls)
	}
	// A boundary with no folder offers nothing to start, and says how to add one.
	empty := []boundaryGroup{{Name: "Empty", Engines: []string{"claude"}, Models: []string{"acme/*"}}}
	m, _ = boundMenu(t, 120, 38, "%2", empty)
	m = boundPress(m, "up", "up", "n")
	if got := menuSnapshot(m); !strings.Contains(got, "none yet: put a session in this boundary with B") {
		t.Fatalf("an empty boundary's new-session screen:\n%s", got)
	}
	if m = boundPress(m, "enter"); m.after != nil {
		t.Fatal("started a session with no folder")
	}
}
