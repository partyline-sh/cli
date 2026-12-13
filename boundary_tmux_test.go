package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// In a real tmux server, with a stand-in for the engine: a session in a boundary starts on the
// boundary's default model, one the boundary does not list is not started and is reported, and a
// relaunch the boundary refuses leaves the pane as it was.
func TestBoundaryTmuxStartsOnlyWhatIsAllowed(t *testing.T) {
	refused := modelTmux(t, "ptln-test-boundary1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{Path: dir, Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	// opencode takes its model from its project file; partyline adds nothing to its command.
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(`{"model": "acme/secure-large"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	notListed := `not starting "claude · work": the boundary ` + dir + " allows only the engine opencode, and claude is not one of them. `ptln boundary check " + dir + "` shows the boundary"

	// Alone, the refused session is the error and nothing is started.
	claude := Spec{Label: "claude · work", Key: "ses_claude", Argv: []string{"claude"}, Dir: dir}
	if _, err := tmuxMerge([]Spec{claude}); err == nil || err.Error() != notListed {
		t.Fatalf("tmuxMerge(claude) = %v, want %s", err, notListed)
	}
	if tmuxCmd("has-session", "-t", tmuxSessionName).Run() == nil {
		t.Fatal("a refused session was started")
	}

	// In a set, the allowed session opens, with its command as it was, and the refusal is reported.
	*refused = nil
	pane, err := tmuxMerge([]Spec{claude, {Label: "opencode · work", Key: "new-opencode-1", Argv: []string{"opencode"}, Dir: dir}})
	if err != nil || paneCount(t) != 1 {
		t.Fatalf("tmuxMerge = %q, %v with %d panes", pane, err, paneCount(t))
	}
	if !reflect.DeepEqual(*refused, []string{notListed}) {
		t.Fatalf("reported %q, want %q", *refused, notListed)
	}
	sp, ok := paneSpec(pane)
	if !ok || sp.LaunchModel != "" || !reflect.DeepEqual(sp.Argv, []string{"opencode"}) {
		t.Fatalf("pane spec = %+v, %v", sp, ok)
	}
	if got := strings.Fields(waitFile(t, os.Getenv("OPENCODE_ARGS"))); len(got) != 0 {
		t.Fatalf("the engine was started with %q", got)
	}

	// A relaunch onto a model the boundary does not list leaves the pane running what it was.
	*refused = nil
	tgt := &tmuxSessionTarget{pane: pane}
	tgt.SetPendingReattach(Spec{Label: "opencode · work", Key: "new-opencode-1", Argv: []string{"opencode"}, Dir: dir, LaunchModel: "other/large"})
	tgt.drain()
	want := `not starting "opencode · work": the boundary ` + dir + " allows only the model acme/secure-*, and other/large matches none of them. `ptln boundary check " + dir + "` shows the boundary"
	if !reflect.DeepEqual(*refused, []string{want}) {
		t.Fatalf("reattach refusal = %q, want %q", *refused, want)
	}
	if now, _ := paneSpec(pane); !reflect.DeepEqual(now.Argv, []string{"opencode"}) {
		t.Errorf("a refused relaunch changed the pane: %+v", now)
	}

	// A relaunch with no folder of its own starts where the pane was started, which is in the
	// boundary, whatever folder this process is in: that folder is the one asked about, and the
	// one tmux is given.
	t.Chdir(t.TempDir())
	*refused = nil
	tgt.SetPendingReattach(Spec{Label: "claude · work", Key: "new-opencode-1", Argv: []string{"claude"}})
	tgt.drain()
	if !reflect.DeepEqual(*refused, []string{notListed}) {
		t.Fatalf("a relaunch with no folder of its own: %q, want %q", *refused, notListed)
	}
	*refused = nil
	// --continue resumes the folder's last session, whose model opencode's store says is allowed.
	opencodeStore(t, os.Getenv("HOME"))(`INSERT INTO session_v2 VALUES ('ses_1', '`+dir+`')`,
		`INSERT INTO session_message VALUES ('m1', 'ses_1', 'assistant', 1, 100, '{"model":{"providerID":"acme","id":"secure-large"}}')`)
	tgt.SetPendingReattach(Spec{Label: "opencode · work", Key: "new-opencode-1", Argv: []string{"opencode", "--continue"}})
	tgt.drain()
	if now, _ := paneSpec(pane); len(*refused) != 0 || now.Dir != dir || !reflect.DeepEqual(now.Argv, []string{"opencode", "--continue"}) {
		t.Fatalf("an allowed relaunch with no folder of its own: %+v, refused %q", now, *refused)
	}
	// If tmux cannot say where the pane starts, nothing is started.
	*refused = nil
	lost := &tmuxSessionTarget{pane: "%987654"}
	lost.SetPendingReattach(Spec{Label: "opencode · work", Argv: []string{"opencode"}})
	lost.drain()
	if want := `not starting "opencode · work": tmux could not say which folder its pane starts in, so whether it is in a boundary is unknown. ` + "`ptln boundary ls` lists the boundaries"; !reflect.DeepEqual(*refused, []string{want}) {
		t.Fatalf("a pane tmux does not know: %q", *refused)
	}

	// Outside the boundary nothing changes: the same session starts as it always did.
	*refused = nil
	other, err := tmuxMerge([]Spec{{Label: "opencode · else", Key: "new-opencode-2", Argv: []string{"opencode"}, Dir: t.TempDir()}})
	if err != nil || len(*refused) != 0 {
		t.Fatal(err, *refused)
	}
	if sp, _ := paneSpec(other); sp.LaunchModel != "" || !reflect.DeepEqual(sp.Argv, []string{"opencode"}) {
		t.Fatalf("a session outside the boundary: %+v", sp)
	}
}
