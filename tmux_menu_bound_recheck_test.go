package main

import (
	"strings"
	"testing"
)

// B's confirmation is worked out again when it is confirmed. A change since it was shown (here a
// session that moved into the folder) shows the new plan and does nothing until ⏎ again.
func TestBoundaryConfirmRechecksBeforeActing(t *testing.T) {
	m, f := boundMenu(t, 120, 38, "%2", fixGroups())
	m = boundPress(m, "B", "enter")
	moved := fixItems()
	for i := range moved {
		if moved[i].paneID == "%3" {
			moved[i].dir = fixOther + "/moved"
		}
	}
	f.rows = moved
	m = boundPress(m, "enter")
	if len(f.calls) != 0 || m.bui.screen != bsConfirm || !strings.Contains(m.bui.note, "changed since it was shown") {
		t.Fatalf("a changed plan acted or did not say so: %v screen %v note %q", f.calls, m.bui.screen, m.bui.note)
	}
	if !strings.Contains(menuSnapshot(m), "codex is not allowed in FINANCE") {
		t.Fatalf("the new plan is not shown:\n%s", menuSnapshot(m))
	}
	m = boundPress(m, "enter")
	if got := strings.Join(f.calls, "|"); !strings.HasPrefix(got, "declare /work/notes --to FINANCE") || !strings.Contains(got, "close 3") {
		t.Fatalf("confirmed again: %v", f.calls)
	}
	// Unchanged, one ⏎ does it.
	m, f = boundMenu(t, 120, 38, "%2", fixGroups())
	if m = boundPress(m, "B", "enter", "enter"); len(f.calls) == 0 || m.bui.screen != bsNone {
		t.Fatalf("an unchanged plan: %v screen %v", f.calls, m.bui.screen)
	}
}

// A pane closed, or now running another session, since the plan was made is skipped and named.
func TestBoundaryActsOnlyOnTheSessionShown(t *testing.T) {
	it := tmuxMenuItem{num: "4", paneID: "%4", nativeID: fixClaudeID, sessKey: "k1", argv: []string{"claude"}}
	spec := fixtureEncoded(Spec{Key: "k1", Argv: []string{"claude"}})
	real := menuPaneNow
	defer func() { menuPaneNow = real }()
	for _, c := range []struct {
		key, spec string
		open      bool
		want      string
	}{
		{fixClaudeID, spec, true, ""},
		{"", "", false, "tab 4 is no longer open"},
		{"99999999-2222-3333-4444-555555555555", spec, true, "now runs another session"},
		{fixClaudeID, fixtureEncoded(Spec{Key: "k1", Argv: []string{"claude", "--resume", "x"}}), true, "now runs another session"},
	} {
		menuPaneNow = func(string) (string, string, bool) { return c.key, c.spec, c.open }
		err := menuSameSession(it, "closed")
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", c.want, err)
		}
		if c.want != "" {
			if err := menuClose(it); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("menuClose acted on %q: %v", c.want, err)
			}
		}
	}
}

// B applies add's rule: a folder that holds another boundary's folder is refused on the
// confirmation, before anything is done.
func TestBoundaryPickerRefusesAFolderHoldingAnotherBoundary(t *testing.T) {
	groups := append(fixGroups(), boundaryGroup{Name: "Tight", Engines: []string{"claude"}, Models: []string{"acme/*"},
		Folders: []boundaryFolder{{Path: fixOther + "/secret"}}})
	m, f := boundMenu(t, 120, 38, "%2", groups)
	m = boundPress(m, "B", "enter")
	if !strings.Contains(m.bui.plan.refuse, "/work/notes holds /work/notes/secret, a folder of the boundary Tight") {
		t.Fatalf("refuse %q", m.bui.plan.refuse)
	}
	if m = boundPress(m, "enter"); len(f.calls) != 0 {
		t.Fatalf("acted: %v", f.calls)
	}
}
