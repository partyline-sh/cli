package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// modelTmux starts from a clean private tmux server whose panes can run a stand-in `opencode`

// (a script that sleeps), and collects the launches that were refused.

func modelTmux(t *testing.T, socket string) *[]string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	bin := t.TempDir()
	// It writes the words it was started with to $OPENCODE_ARGS, so a test can read what reached it.
	script := "#!/bin/sh\n[ -n \"$OPENCODE_ARGS\" ] && printf '%s\\n' \"$@\" > \"$OPENCODE_ARGS\"\nexec sleep 300\n"
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_ARGS", filepath.Join(t.TempDir(), "opencode-args"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	tmuxTestLocale(t)
	t.Setenv("PARTYLINE_TMUX_SOCKET", socket)
	t.Cleanup(func() { _ = tmuxCmd("kill-server").Run() })
	tmuxKillTestServer(t)
	var refused []string
	old, oldShow := reportLaunchRefused, showNotices
	reportLaunchRefused = func(errs ...error) {
		for _, err := range errs {
			refused = append(refused, err.Error())
		}
	}
	showNotices = func(bool) (string, bool) { return "", false } // no notice window among the panes being counted
	t.Cleanup(func() { reportLaunchRefused, showNotices = old, oldShow })
	return &refused
}

func paneCount(t *testing.T) int {
	t.Helper()
	out, _ := tmuxCmd("list-panes", "-s", "-t", tmuxSessionName, "-F", "#{pane_id}").Output()
	return len(strings.Fields(string(out)))
}

// The pane is where a live session's model is read from (the menus, the workspace snapshot, the

// keep-going reattach). tmuxMerge itself puts the model on the argv, so a path that forgot to

// prepare its spec still starts on it; the tag carries it; a respawn keeps it.

func TestTmuxPaneCarriesTheLaunchModel(t *testing.T) {
	refused := modelTmux(t, "ptln-test-model1")
	pane, err := tmuxMerge([]Spec{{Label: "opencode · x", Key: "new-opencode-7", Argv: []string{"opencode"}, Dir: t.TempDir(), LaunchModel: testModel}})
	if err != nil || len(*refused) != 0 {
		t.Fatal(err, *refused)
	}
	sp, ok := paneSpec(pane)
	if !ok || sp.LaunchModel != testModel || !reflect.DeepEqual(sp.Argv, []string{"opencode", "-m", testModel}) {
		t.Fatalf("pane spec = %+v, %v", sp, ok)
	}
	if m := readLaunchModels(); len(m) != 0 {
		t.Fatalf("a placeholder pane was written to the store: %+v", m)
	}
	if specs := tmuxWorkspaceSpecs(); len(specs) != 1 || specs[0].LaunchModel != testModel {
		t.Fatalf("workspace snapshot = %+v", specs)
	}
	tgt := &tmuxSessionTarget{pane: pane}
	if got := tgt.ActiveLaunchModel(); got != testModel {
		t.Fatalf("ActiveLaunchModel = %q", got)
	}
	tgt.SetPendingReattach(Spec{Label: "opencode · x", Key: "ses_42", Argv: []string{"opencode", "--session", "ses_42"}, LaunchModel: tgt.ActiveLaunchModel()})
	tgt.drain()
	sp, ok = paneSpec(pane)
	if !ok || sp.Key != "ses_42" || !reflect.DeepEqual(sp.Argv, []string{"opencode", "-m", testModel, "--session", "ses_42"}) {
		t.Fatalf("after the reattach: %+v, %v", sp, ok)
	}
	// now the pane's key is a session id, and that id has its record
	if got := recordedLaunchModel(aiSession{Tool: "opencode", ID: "ses_42"}); got != testModel {
		t.Errorf("record for the session id = %q", got)
	}
}

// realShowNotices is the notice window itself; modelTmux replaces showNotices for other tests.

func waitFile(t *testing.T, path string) string {
	t.Helper()
	for i := 0; i < 100; i++ {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return string(b)
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("%s was never written", path)
	return ""
}

// The reviewer's scenario, through the real pairing (claimCodexPlaceholders) and the real retag.

// A pane is started on a model under a codex placeholder. A codex started BY HAND in the same

// folder three seconds later is the only thread there when the claim runs, so the claim pairs the

// pane with it. That pairing is a guess, and it must not become a record: the hand-started thread

// has no model in the store, and reopening it from the picker passes no model flag.

// An id with brackets ("sonnet[1m]") reaches the program as it is, through a new window and

// through a respawn: no shell, no tmux format, no glob stands between.

// tmux expands formats in the value of -c. A folder whose name holds `#{...}` must still be the

// folder the pane starts in.

// The notice window: nothing without a session unless asked to create one; then one window that

// prints every queued notice, and the queue is empty.

func TestTmuxRefusesASessionItCannotPutOnItsModel(t *testing.T) {
	refused := modelTmux(t, "ptln-test-model3")
	bad := Spec{Label: "bad", Key: "ses_bad", Argv: []string{"sleep", "300"}, Dir: t.TempDir(), LaunchModel: testModel}
	want := `not starting "bad": --model: "sleep" is not an engine partyline knows`
	if _, err := tmuxMerge([]Spec{bad}); err == nil || err.Error() != want {
		t.Fatalf("tmuxMerge(bad) = %v, want %q", err, want)
	}
	if tmuxCmd("has-session", "-t", tmuxSessionName).Run() == nil {
		t.Fatal("a refused session was started")
	}
	good := Spec{Label: "good", Key: "ses_good", Argv: []string{"opencode", "--session", "ses_good"}, Dir: t.TempDir(), LaunchModel: testModel}
	*refused = nil
	pane, err := tmuxMerge([]Spec{bad, good})
	if err != nil || paneCount(t) != 1 {
		t.Fatalf("tmuxMerge(bad, good) = %q, %v with %d panes", pane, err, paneCount(t))
	}
	if sp, _ := paneSpec(pane); sp.Key != "ses_good" {
		t.Fatalf("opened %+v", sp)
	}
	if !reflect.DeepEqual(*refused, []string{want}) {
		t.Fatalf("reported %q, want %q", *refused, want)
	}
	if m := readLaunchModels(); m["ses_bad"].Model != "" {
		t.Errorf("a refused session was recorded: %+v", m)
	}
	// a reattach that cannot be put on its model leaves the pane running what it was
	tgt := &tmuxSessionTarget{pane: pane}
	*refused = nil
	tgt.SetPendingReattach(Spec{Label: "good", Key: "ses_good", Argv: []string{"opencode", "-c", "x", "-mfoo"}, LaunchModel: testModel})
	tgt.drain()
	if len(*refused) != 1 || !strings.Contains((*refused)[0], `not starting "good"`) {
		t.Fatalf("reattach refusal = %q", *refused)
	}
	if sp, _ := paneSpec(pane); !reflect.DeepEqual(sp.Argv, []string{"opencode", "-m", testModel, "--session", "ses_good"}) {
		t.Errorf("a refused reattach changed the pane: %+v", sp)
	}
}

// tmux ends a command at an argument that ends in `;`. A session's argv, label and folder are

// data: a word ending in `;` must reach the pane as that word, and the words after it must not

// run as a tmux command (here: kill-server).

// Bare `ptln` with a saved set in which every session is refused: it still starts, on a window

// that says which sessions were not started and why, and the refused sessions stay in the saved

// set through the next save (which is built from the live panes).
