package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// What a review of the boundary commands found: a dry run and its --yes acting on different
// sessions, ambiguous names resolved silently, an unknown model handled two ways, and a boundary
// read as ok when nothing is known of its sessions' rules.

// renumbered is the fixture after windows were renumbered: tab 2 is now the session that was 4.
func renumbered() []tmuxMenuItem {
	rows := fixItems()
	for i := range rows {
		switch rows[i].paneID {
		case "%2":
			rows[i].num, rows[i].key = "4", "4"
		case "%4":
			rows[i].num, rows[i].key = "2", "2"
		}
	}
	return rows
}

func TestBoundaryPlanIDsAndStableSessions(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	out, err := runManage(t, f, "", "move", "2", "--to", "FINANCE", "--dry-run", "--json")
	var dry planOutput
	if err != nil || json.Unmarshal([]byte(out), &dry) != nil || dry.Plan.ID == "" || dry.Plan.Session.Pane != "%2" {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	text, _ := runManage(t, f, "", "move", "2", "--to", "FINANCE", "--dry-run")
	if !strings.Contains(text, "restart  2  %2  notes") || !strings.Contains(text, "plan "+dry.Plan.ID) {
		t.Fatalf("the text does not name panes and the plan:\n%s", text)
	}
	// The windows renumber: "2" is now another session. --plan refuses, and does nothing.
	f.rows = renumbered()
	if _, err := runManage(t, f, "", "move", "2", "--to", "FINANCE", "--yes", "--plan", dry.Plan.ID); err == nil || !strings.Contains(err.Error(), "no longer "+dry.Plan.ID) || len(f.calls) != 0 {
		t.Fatalf("--plan after a renumber: %v %v", err, f.calls)
	}
	// The pane id names the same session whatever the windows are numbered.
	if out, err := runManage(t, f, "", "move", "%2", "--to", "FINANCE", "--dry-run", "--json"); err != nil || !strings.Contains(out, `"id": "`+dry.Plan.ID+`"`) {
		t.Fatalf("by pane id after a renumber: %v\n%s", err, out)
	}
	// A tab resolved, then the pane given to another session before acting: nothing is done.
	f = &fakeBound{groups: fixGroups()}
	f.then = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%2" {
			it.sessKey, it.nativeID, it.label = "other", "99999999-2222-3333-4444-555555555555", "other work"
		}
	})
	if _, err := runManage(t, f, "", "move", "2", "--to", "FINANCE", "--yes"); err == nil || len(f.calls) != 0 {
		t.Fatalf("the pane changed hands: %v %v", err, f.calls)
	}
	// A session that started a turn since it was shown is shown again, working now.
	f = &fakeBound{groups: fixGroups()}
	f.then = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%1" {
			it.status = "active"
		}
	})
	if out, err := runManage(t, f, "", "move", "2", "--to", "FINANCE", "--yes"); err == nil || len(f.calls) != 0 || !strings.Contains(out, workingNow) {
		t.Fatalf("a session started working: %v %v\n%s", err, f.calls, out)
	}
}

func TestBoundarySessionRefAmbiguity(t *testing.T) {
	rows := fixItems()
	rows = append(rows, tmuxMenuItem{label: "split half", num: "2", paneID: "%9", engine: "claude", sessKey: "k9"},
		tmuxMenuItem{label: "3", num: "7", paneID: "%7", engine: "claude", sessKey: "k7"})
	_, err := boundarySessionRef(rows, "2")
	if err == nil || !strings.Contains(err.Error(), "2.1 %2 (notes)") || !strings.Contains(err.Error(), "2.2 %9 (split half)") {
		t.Fatalf("a split tab: %v", err)
	}
	if it, err := boundarySessionRef(rows, "2.2"); err != nil || it.paneID != "%9" {
		t.Fatalf("2.2: %v %v", it.paneID, err)
	}
	if _, err := boundarySessionRef(rows, "3"); err == nil || !strings.Contains(err.Error(), "%3") || !strings.Contains(err.Error(), "%7") {
		t.Fatalf("a number that is one tab and another's title: %v", err)
	}
	if it, err := boundarySessionRef(rows, "%7"); err != nil || it.paneID != "%7" {
		t.Fatalf("a pane id: %v %v", it.paneID, err)
	}
}

func TestBoundaryUnknownModelIsOneRule(t *testing.T) {
	unknown := func(it *tmuxMenuItem) {
		if it.paneID == "%2" || it.paneID == "%3" {
			it.model, it.launchModel = "", ""
		}
	}
	rows := fixRows(unknown)
	g := fixGroups()[0]
	in := fakeMember(fixOther, g)
	steps := map[string]boundStep{}
	for _, s := range boundaryPlanFor(rows[1], g, fixOther, rows, in).steps {
		steps[s.it.paneID] = s
	}
	// In the folder, with a default model: restarted on it, and said.
	if s := steps["%2"]; s.kind != stepRestart || s.model != "acme/secure-large" || !strings.Contains(s.why, "on acme/secure-large") || !strings.Contains(s.why, "its model is not known here, so it starts on acme/secure-large, FINANCE's default") {
		t.Fatalf("in the folder: %+v", s)
	}
	// Elsewhere: restarted with no model named, and said.
	if s := steps["%3"]; s.kind != stepBlock || s.model != "" || !strings.Contains(s.why, "the engine's own default model") {
		t.Fatalf("elsewhere: %+v", s)
	}
	// In the folder with no default model: closed, and said why.
	g.DefaultModel = ""
	p := boundaryPlanFor(tmuxMenuItem{dir: fixOther}, g, fixOther, rows, in)
	for _, s := range p.steps {
		if s.it.paneID == "%2" && (s.kind != stepClose || !strings.Contains(s.why, "model unknown")) {
			t.Fatalf("no default: %+v", s)
		}
	}
}

func TestBoundaryStatusUnknownRules(t *testing.T) {
	rows := fixRows(func(it *tmuxMenuItem) { it.stale, it.staleFor = false, nil }) // tab 1 records no rules
	b := boundarySummaryOf(fixGroups(), rows, nil).Boundaries[0]
	if b.Status != boundaryUnknown || b.ToRestart != 1 || !strings.Contains(b.Why, "restart checks it") {
		t.Fatalf("status: %+v", b)
	}
	p := boundaryRestartPlan(fixGroups()[0], rows)
	if len(p.steps) != 1 || p.steps[0].it.paneID != "%1" || !strings.Contains(p.steps[0].why, "was not recorded") {
		t.Fatalf("restart offers: %+v", p.steps)
	}
	if !strings.HasPrefix(statusLine(b), "unknown (restart to check, 1)") {
		t.Fatalf("status line: %q", statusLine(b))
	}
}

func TestBoundaryCommandOutputDetails(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	// A refusal is said once, and the engine and model advice only where the rules refused.
	out, err := runManage(t, f, "", "move", "3", "--to", "FINANCE", "--dry-run")
	if err == nil || strings.Contains(out, "codex is not allowed") || !strings.Contains(err.Error(), "codex is not allowed") || !strings.Contains(out, "never switched") {
		t.Fatalf("refusal by the rules: %v\n%s", err, out)
	}
	out, err = runManage(t, f, "", "move", "1", "--to", "FINANCE", "--dry-run")
	if err == nil || strings.Contains(out, "never switched") {
		t.Fatalf("a refusal that is not the rules': %v\n%s", err, out)
	}
	// A close is headed as a session, not a boundary.
	if out, _ := runManage(t, f, "", "close", "notes", "--dry-run"); !strings.Contains(out, "The session:") || strings.Contains(out, "In the boundary:") {
		t.Fatalf("close heading:\n%s", out)
	}
	// Every step failing is not done.
	f.failOn = "restart"
	f.rows = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%5" {
			it.nativeID = "cccccccc-2222-3333-4444-555555555555"
		}
	})
	out, _ = runManage(t, f, "", "restart", "FINANCE", "--yes", "--json")
	var got planOutput
	if json.Unmarshal([]byte(out), &got) != nil || got.Done || len(got.Result.Steps) == 0 || got.Result.Steps[0].Done || got.Result.Steps[0].Error == "" {
		t.Fatalf("all failed:\n%s", out)
	}
	// A session of a split window is named 4.2, not tab 4.
	f = &fakeBound{groups: fixGroups()}
	f.rows = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%4" {
			it.ref = "4.2"
		}
	})
	if out, _ := runManage(t, f, "", "move", "2", "--to", "FINANCE", "--dry-run"); !strings.Contains(out, "close    4.2  %4") {
		t.Fatalf("split ref:\n%s", out)
	}
}
