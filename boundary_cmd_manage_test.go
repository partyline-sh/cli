package main

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// `ptln boundary show|move|restart|close` on the menu fixture, through fake actions: what each
// prints, its JSON, and that nothing is done until it is confirmed.

func runManage(t *testing.T, f *fakeBound, in string, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	err := boundaryManageCmd(f.acts(), args[0], args[1:], strings.NewReader(in), &out)
	return out.String(), err
}

func TestBoundaryMoveDryRunAndConfirm(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	out, err := runManage(t, f, "", "move", "2", "--to", "FINANCE", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Move 2 (%2, notes) into FINANCE", "Its folder /work/notes joins the boundary.", "In this folder:",
		"restart  2  %2  notes", "close    4  %4  opencode notes", "Elsewhere, so they can no longer read its folders:",
		"leave    5  %5  old codex", "Dry run: nothing was done."} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks %q:\n%s", want, out)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("a dry run acted: %v", f.calls)
	}
	// Not a terminal and no --yes: refused, nothing done.
	if _, err := runManage(t, f, "y\n", "move", "2", "--to", "FINANCE"); err == nil || !strings.Contains(err.Error(), "--yes") || len(f.calls) != 0 {
		t.Fatalf("unconfirmed: %v %v", err, f.calls)
	}
	// At a terminal, anything but y does nothing.
	boundaryInteractive = func(io.Reader) bool { return true }
	t.Cleanup(func() { boundaryInteractive = func(io.Reader) bool { return false } })
	if _, err := runManage(t, f, "n\n", "move", "2", "--to", "FINANCE"); err == nil || len(f.calls) != 0 {
		t.Fatalf("answered n: %v %v", err, f.calls)
	}
	out, err = runManage(t, f, "y\n", "move", "2", "--to", "FINANCE")
	if err != nil {
		t.Fatal(err)
	}
	want := "declare /work/notes --to FINANCE|restart 2 on acme/secure-small|restart 1 on acme/secure-large|restart 3 on acme/standard|close 4"
	if strings.Join(f.calls, "|") != want {
		t.Fatalf("did %v", f.calls)
	}
	if !strings.Contains(out, "/work/notes is now in FINANCE. 1 restarted, 1 closed, 2 elsewhere restarted, 1 elsewhere still need a restart") {
		t.Fatalf("result:\n%s", out)
	}
}

func TestBoundaryMoveJSONAndRefusal(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	out, err := runManage(t, f, "", "move", "2", "--to=FINANCE", "--dry-run", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got planOutput
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if got.Done || got.Result != nil || got.Plan.Folder != fixOther || len(got.Plan.Steps) != 5 || got.Plan.Steps[3].Action != "close" || got.Plan.Session.Tab != "2" {
		t.Fatalf("json: %+v", got)
	}
	out, err = runManage(t, f, "", "move", "2", "--to", "FINANCE", "--yes", "--json")
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || !got.Done || got.Result.Restarted != 1 || got.Result.Closed != 1 || got.Result.Blocked != 2 || got.Result.Waiting != 1 {
		t.Fatalf("done json: %v %s", err, out)
	}
	// codex is not allowed: refused, said, an error, and nothing done.
	f.calls = nil
	out, err = runManage(t, f, "", "move", "3", "--to", "FINANCE", "--yes")
	if err == nil || !strings.Contains(err.Error(), "not possible: codex is not allowed in FINANCE") || !strings.Contains(out, "never switched") || len(f.calls) != 0 {
		t.Fatalf("refusal: %v %v\n%s", err, f.calls, out)
	}
}

// What a fresh reading says differs from what was shown: nothing is done, and the new plan is
// printed.
func TestBoundaryMoveChangedBeforeDone(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	f.rows = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%4" {
			it.model = "acme/secure-small" // allowed now: restarted rather than closed
		}
	})
	acts := f.acts()
	shown, chosen, g, _ := (&fakeBound{groups: fixGroups()}).acts().planMove("2", "FINANCE")
	res, now := acts.moveNow(chosen.paneID, g, shown, false)
	if !res.Changed || len(f.calls) != 0 || now.steps[3].kind != stepRestart {
		t.Fatalf("changed: %+v %v %+v", res, f.calls, now.steps)
	}
}

func TestBoundaryRestartAndCloseCommands(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	f.rows = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%1" {
			it.rulesTag = "old"
		}
		if it.paneID == "%5" {
			it.nativeID = "cccccccc-2222-3333-4444-555555555555"
		}
	})
	out, err := runManage(t, f, "", "restart", "FINANCE", "--dry-run")
	if err != nil || !strings.Contains(out, "In the boundary:") || !strings.Contains(out, "restart  1  %1  billing api  same conversation, on acme/secure-large, under its rules as they are now") ||
		!strings.Contains(out, "restart  5  %5  old codex") || len(f.calls) != 0 {
		t.Fatalf("restart dry run: %v %v\n%s", err, f.calls, out)
	}
	if _, err := runManage(t, f, "", "restart", "FINANCE", "--yes"); err != nil || strings.Join(f.calls, "|") != "restart 1 on acme/secure-large|restart 5 on acme/standard" {
		t.Fatalf("restart: %v %v", err, f.calls)
	}
	f.calls = nil
	out, err = runManage(t, f, "", "close", "notes", "--json")
	if err == nil || len(f.calls) != 0 || !strings.Contains(out, `"action": "close"`) {
		t.Fatalf("close without --yes: %v %v\n%s", err, f.calls, out)
	}
	if out, err := runManage(t, f, "", "close", "notes", "--yes"); err != nil || strings.Join(f.calls, "|") != "close 2" || !strings.Contains(out, "`ptln llms resume "+fixClaudeID+"` opens it again") {
		t.Fatalf("close: %v %v\n%s", err, f.calls, out)
	}
	// Nothing to restart: said, and no error.
	f.rows = fixRows(func(it *tmuxMenuItem) { it.stale, it.staleFor, it.rulesTag = false, nil, fixGroups()[0].rulesHash() })
	if out, err := runManage(t, f, "", "restart", "FINANCE"); err != nil || !strings.Contains(out, "Nothing to do.") {
		t.Fatalf("nothing: %v\n%s", err, out)
	}
}

func TestBoundaryShowCommand(t *testing.T) {
	f := &fakeBound{groups: fixGroups()}
	f.rows = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%1" {
			it.rulesTag = "old"
		}
	})
	out, err := runManage(t, f, "", "show", "finance")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"FINANCE  needs restart (2): 1 session here started under other rules; 1 session elsewhere can still read its folders",
		"allowed        claude, opencode · acme/secure-*", "starts on      acme/secure-large", "folders        /work/billing",
		"tab 1  billing api  claude  acme/secure-large  needs you  restart to apply", "Need a restart to be kept from this boundary:", "tab 5  old codex",
		"`ptln boundary restart FINANCE` restarts them"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	out, err = runManage(t, f, "", "show", "FINANCE", "--json")
	var b boundaryInfo
	if err != nil || json.Unmarshal([]byte(out), &b) != nil || b.Status != boundaryRestart || b.Sessions[0].Rules != rulesApply {
		t.Fatalf("json: %v %s", err, out)
	}
	if _, err := runManage(t, f, "", "show", "nope"); err == nil {
		t.Fatal("an unknown boundary was shown")
	}
	for _, bad := range [][]string{{"show"}, {"move", "2"}, {"restart", "FINANCE", "--to", "x"}, {"show", "FINANCE", "--yes"}} {
		if _, err := runManage(t, f, "", bad...); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}
