package main

import (
	"strings"
	"testing"
)

// The summary's status per boundary and the rules state per session, on the menu fixture
// (tmux_menu_bound_fixture_test.go): FINANCE allows claude and opencode on acme/secure-*, tab 1
// works in it, tab 5 elsewhere still needs a restart to be kept from it.

func fixRows(edit func(it *tmuxMenuItem)) []tmuxMenuItem {
	rows := fixItems()
	for i := range rows {
		if edit != nil && rows[i].paneID != "" {
			edit(&rows[i])
		}
	}
	return rows
}

func TestBoundarySummaryStatus(t *testing.T) {
	g := fixGroups()[0]
	current := func(it *tmuxMenuItem) {
		if it.paneID == "%1" {
			it.rulesTag = g.rulesHash()
		}
	}
	// Tab 5 elsewhere can still read the folder: needs restart, though tab 1 is current.
	sum := boundarySummaryOf(fixGroups(), fixRows(current), nil)
	b := sum.Boundaries[0]
	if b.Status != boundaryRestart || b.ToRestart != 1 || len(b.Elsewhere) != 1 || b.Elsewhere[0].Tab != "5" {
		t.Fatalf("stale elsewhere: %+v", b)
	}
	if len(b.Sessions) != 1 || b.Sessions[0].Rules != rulesCurrent || b.Sessions[0].Boundary != "FINANCE" {
		t.Fatalf("sessions: %+v", b.Sessions)
	}
	if len(sum.Outside) != 4 {
		t.Fatalf("not in a boundary: %+v", sum.Outside)
	}
	// Nothing stale and tab 1 current: ok.
	sum = boundarySummaryOf(fixGroups(), fixRows(func(it *tmuxMenuItem) { current(it); it.stale, it.staleFor = false, nil }), nil)
	if b := sum.Boundaries[0]; b.Status != boundaryOK || b.ToRestart != 0 {
		t.Fatalf("ok: %+v", b)
	}
	// The rules changed since tab 1 started: restart to apply.
	sum = boundarySummaryOf(fixGroups(), fixRows(func(it *tmuxMenuItem) { it.rulesTag, it.stale, it.staleFor = "0123", false, nil }), nil)
	if b := sum.Boundaries[0]; b.Status != boundaryRestart || b.Sessions[0].Rules != rulesApply || !strings.Contains(b.Why, "started under other rules") {
		t.Fatalf("restart to apply: %+v", b)
	}
	// A pane an older partyline started records nothing: not known, and the boundary is unknown
	// until a restart checks it.
	sum = boundarySummaryOf(fixGroups(), fixRows(func(it *tmuxMenuItem) { it.stale, it.staleFor = false, nil }), nil)
	if b := sum.Boundaries[0]; b.Status != boundaryUnknown || b.Sessions[0].Rules != rulesUnknown {
		t.Fatalf("not known: %+v", b)
	}
	// A session on a model it does not allow, and a boundary that allows no engine: blocked.
	sum = boundarySummaryOf(fixGroups(), fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%1" {
			it.bound.outside, it.bound.model = true, "acme/standard"
		}
	}), nil)
	if b := sum.Boundaries[0]; b.Status != boundaryBlocked || !strings.Contains(b.Why, "tab 1 on acme/standard") {
		t.Fatalf("outside: %+v", b)
	}
	groups := fixGroups()
	groups[0].Engines = nil
	if b := boundarySummaryOf(groups, fixItems(), nil).Boundaries[0]; b.Status != boundaryBlocked || !strings.Contains(b.Why, "no engine") {
		t.Fatalf("no engine: %+v", b)
	}
	// A folder no longer on disk is named.
	if b := boundarySummaryOf(fixGroups(), fixItems(), func(string) bool { return false }).Boundaries[0]; len(b.Missing) != 1 {
		t.Fatalf("missing: %+v", b)
	}
}

// Moving a session in: every case the plan distinguishes.
func TestBoundaryMovePlanCases(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	acts := f.acts()
	plan, chosen, g, err := acts.planMove("2", "finance")
	if err != nil || chosen.paneID != "%2" || g.Name != "FINANCE" {
		t.Fatalf("plan: %v %+v %+v", err, chosen, g)
	}
	v := plan.view(g, &chosen)
	got := map[string]string{}
	for _, s := range v.Steps {
		got[s.Session.Tab] = s.Action + " " + s.Where + ": " + s.Why
	}
	want := map[string]string{
		"2": "restart folder: same conversation, on acme/secure-small",                                               // allowed engine and model
		"4": "close folder: acme/standard is not on FINANCE's model list",                                            // disallowed model
		"1": "restart elsewhere: same conversation, on acme/secure-large",                                            // can read the folder
		"3": "restart elsewhere: same conversation, on acme/standard",                                                // codex elsewhere, blockable
		"5": "leave elsewhere: its conversation id is not known: left running, can read this folder until restarted", // no id
	}
	for tab, w := range want {
		if got[tab] != w {
			t.Errorf("tab %s: %q, want %q", tab, got[tab], w)
		}
	}
	if v.Folder != fixOther || v.Session == nil || v.Session.Tab != "2" {
		t.Fatalf("view: %+v", v)
	}
	// Disallowed engine, and an unknown session: refused, nothing planned.
	if p, _, _, _ := acts.planMove("3", "FINANCE"); p.refuse != "codex is not allowed in FINANCE" || len(p.steps) != 0 {
		t.Errorf("codex: %+v", p)
	}
	if p, _, _, _ := acts.planMove("opencode notes", "FINANCE"); !strings.Contains(p.refuse, "acme/standard is not on FINANCE's model list") {
		t.Errorf("model: %+v", p)
	}
	if _, _, _, err := acts.planMove("1", "FINANCE"); err != nil {
		t.Errorf("already in: %v", err)
	}
	if p, _, _, _ := acts.planMove("1", "FINANCE"); !strings.Contains(p.refuse, "already in") {
		t.Errorf("already in: %+v", p)
	}
	if _, _, _, err := acts.planMove("99", "FINANCE"); err == nil {
		t.Error("an unknown tab was planned")
	}
	if len(f.calls) != 0 {
		t.Fatalf("planning acted: %v", f.calls)
	}
}

// Sessions are named by tab, tab.n in a split, key, conversation id or a title one session has.
func TestBoundarySessionRef(t *testing.T) {
	rows := fixItems()
	rows = append(rows, tmuxMenuItem{label: "notes", num: "2", paneID: "%9", engine: "claude", sessKey: "k9"})
	for ref, pane := range map[string]string{"1": "%1", "#3": "%3", "2.2": "%9", "ses_abc": "%4", fixClaudeID: "%2", "Old Codex": "%5", "k9": "%9"} {
		if it, err := boundarySessionRef(rows, ref); err != nil || it.paneID != pane {
			t.Errorf("%s: %v %s", ref, err, it.paneID)
		}
	}
	for _, ref := range []string{"2", "notes", "", "nope"} {
		if _, err := boundarySessionRef(rows, ref); err == nil {
			t.Errorf("%q resolved", ref)
		}
	}
}

// Restart to apply: the sessions here on other rules, closed when the rules no longer allow them,
// and the sessions elsewhere that can still read the folders.
func TestBoundaryRestartPlan(t *testing.T) {
	g := fixGroups()[0]
	rows := fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%1" {
			it.rulesTag = "old"
		}
	})
	p := boundaryRestartPlan(g, rows)
	if len(p.steps) != 2 || p.steps[0].kind != stepRestart || p.steps[0].it.paneID != "%1" || p.steps[1].kind != stepStale || p.steps[1].it.paneID != "%5" {
		t.Fatalf("plan: %+v", p.steps)
	}
	g.Models = []string{"other/*"}
	if p := boundaryRestartPlan(g, rows); p.steps[0].kind != stepClose || !strings.Contains(p.steps[0].why, "not on FINANCE's model list") {
		t.Fatalf("not allowed any more: %+v", p.steps[0])
	}
}
