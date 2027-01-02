package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	eng "partyline.sh/partyline/internal/engine"
)

// A task for opencode is handed over at its start, not typed: the Spec that is opened carries
// it beside its command, never in it, and nothing is left on the pane for the watcher. What is
// saved of that Spec does not hold it.
func TestDispatchStartHandsOpencodeItsTask(t *testing.T) {
	f := withFakeLauncher(t)
	opencodeVersion(t, 2)
	dir := t.TempDir()
	note, err := menuDispatchStart(dispatchRequest{prompt: " " + dispatchTask + " ", dir: dir, engine: "opencode"})
	if err != nil || len(f.opened) != 1 {
		t.Fatalf("%v, opened %d", err, len(f.opened))
	}
	sp := f.opened[0]
	if sp.FirstPrompt != dispatchTask || !reflect.DeepEqual(sp.Argv, []string{"opencode"}) || sp.Dir != dir || sp.LaunchModel != "" {
		t.Errorf("the session: %+v", sp)
	}
	if len(f.left) != 0 || !strings.Contains(note, "with the task as its first message") {
		t.Errorf("left %v, note %q", f.left, note)
	}
	saved, _ := json.Marshal(sp)
	if strings.Contains(string(saved), "login") || strings.Contains(string(saved), "FirstPrompt") {
		t.Errorf("the saved Spec holds the task: %s", saved)
	}
	var back Spec
	if json.Unmarshal(saved, &back) != nil || back.FirstPrompt != "" || !reflect.DeepEqual(back.Argv, []string{"opencode"}) {
		t.Errorf("the Spec read back: %+v", back)
	}
	// A model cannot be chosen for it: opencode 2 takes none on its command.
	if _, err := menuDispatchStart(dispatchRequest{prompt: "x", dir: dir, engine: "opencode", model: "acme/large"}); err == nil || !strings.Contains(err.Error(), "opencode.json") || len(f.opened) != 1 {
		t.Errorf("opencode with a model: %v, opened %d", err, len(f.opened))
	}
}

// The argument: the text exactly, in one word that cannot be read as a flag of opencode's own,
// straight after the program, once; and only for a text that is one line of the allowed length,
// on an opencode it was measured on.
func TestWithFirstPromptIsOneArgument(t *testing.T) {
	opencodeVersion(t, 2)
	sp := Spec{Label: "opencode", Argv: []string{"opencode", "--auto"}, FirstPrompt: dispatchTask}
	argv, err := withFirstPrompt(sp, sp.Argv)
	if err != nil || !reflect.DeepEqual(argv, []string{"opencode", "--prompt=" + dispatchTask, "--auto"}) {
		t.Fatalf("%q, %v", argv, err)
	}
	if !reflect.DeepEqual(sp.Argv, []string{"opencode", "--auto"}) {
		t.Errorf("the Spec's own command was changed: %q", sp.Argv)
	}
	for _, text := range []string{"--version", "-m other/model", `"quoted" 'single' $(touch x) ` + "`touch y`" + ` ; && | > #{pane_id}`, strings.Repeat("é", eng.FirstPromptMax)} {
		arg, err := eng.FirstPromptArg("opencode", text)
		if err != nil || arg != "--prompt="+text {
			t.Errorf("%q: %q, %v", text, arg, err)
		}
	}
	if plain, err := withFirstPrompt(Spec{Argv: []string{"opencode"}}, []string{"opencode"}); err != nil || !reflect.DeepEqual(plain, []string{"opencode"}) {
		t.Errorf("no first message: %q, %v", plain, err)
	}
	for name, c := range map[string]struct {
		sp   Spec
		want string
	}{
		"two lines":   {Spec{Argv: []string{"opencode"}, FirstPrompt: "a\nb"}, "one line of text"},
		"a control":   {Spec{Argv: []string{"opencode"}, FirstPrompt: "a\x1bb"}, "control character"},
		"too long":    {Spec{Argv: []string{"opencode"}, FirstPrompt: strings.Repeat("x", eng.FirstPromptMax+1)}, "the limit is 2000"},
		"blank":       {Spec{Argv: []string{"opencode"}, FirstPrompt: "  "}, "empty"},
		"gemini":      {Spec{Argv: []string{"gemini"}, FirstPrompt: "x"}, "has not seen it take one"},
		"antigravity": {Spec{Argv: []string{"antigravity"}, FirstPrompt: "x"}, "--prompt-interactive"},
		"goose":       {Spec{Argv: []string{"goose"}, FirstPrompt: "x"}, "goose has no option"},
		"claude":      {Spec{Argv: []string{"claude"}, FirstPrompt: "x"}, "knows no way to hand claude a first message"},
	} {
		if got, err := withFirstPrompt(c.sp, c.sp.Argv); err == nil || got != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	// A command that is no longer the engine's own (a wrapper put in front of it) is not given it.
	if got, err := withFirstPrompt(Spec{Label: "opencode", Argv: []string{"opencode"}, FirstPrompt: "x"}, []string{"wrapper", "opencode"}); err == nil || got != nil {
		t.Errorf("a wrapped command: %q, %v", got, err)
	}
	opencodeVersion(t, 1)
	if _, err := withFirstPrompt(sp, sp.Argv); err == nil || !strings.Contains(err.Error(), "measured on opencode 2 only") {
		t.Errorf("opencode 1: %v", err)
	}
}

// In a real tmux server, with a stand-in for opencode that records its arguments: the first
// start gets the task as one argument, exactly; the pane's saved Spec does not hold it; and a
// relaunch of that pane from what was saved starts opencode without it.
func TestTmuxFirstPromptIsOnTheFirstStartOnly(t *testing.T) {
	refused := modelTmux(t, "ptln-test-prompt1")
	opencodeVersion(t, 2)
	args := os.Getenv("OPENCODE_ARGS")
	task := dispatchTask + ` #{pane_id} "two  spaces"`
	dir := t.TempDir()
	pane, err := tmuxMerge([]Spec{{Label: "opencode", Argv: []string{"opencode"}, Dir: dir, FirstPrompt: task}})
	if err != nil || len(*refused) != 0 {
		t.Fatal(err, *refused)
	}
	if got := waitFile(t, args); got != "--prompt="+task+"\n" {
		t.Fatalf("opencode was started with %q, want the task in one argument", got)
	}
	raw, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{@ptln_spec}").Output()
	decoded, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if len(decoded) == 0 || strings.Contains(string(decoded), "login") || strings.Contains(string(decoded), "prompt") {
		t.Fatalf("the pane's saved Spec: %s", decoded)
	}
	saved, ok := paneSpec(pane)
	if !ok || saved.FirstPrompt != "" || !reflect.DeepEqual(saved.Argv, []string{"opencode"}) {
		t.Fatalf("the saved Spec: %+v", saved)
	}
	// Relaunched from what was saved (the menu's relaunch, keep-going): no task.
	_ = os.Remove(args)
	tgt := &tmuxSessionTarget{pane: pane}
	tgt.SetPendingReattach(saved)
	tgt.drain()
	if got := waitFile(t, args); strings.TrimSpace(got) != "" {
		t.Errorf("a relaunch started opencode with %q", got)
	}
	// Restored into a new server from what was saved (tmuxMerge of the saved set): no task.
	_ = tmuxCmd("kill-server").Run()
	_ = os.Remove(args)
	saved.Key = "ses_restored"
	if _, err := tmuxMerge([]Spec{saved}); err != nil {
		t.Fatal(err)
	}
	if got := waitFile(t, args); strings.TrimSpace(got) != "" {
		t.Errorf("a restore started opencode with %q", got)
	}
}

// A boundary still decides: with a first message, opencode starts only where its project file
// names a model the boundary allows and names no other, and the launch check is asked on the
// way through the form's start and again in the launch itself.
func TestFirstPromptKeepsTheBoundaryRules(t *testing.T) {
	refused := modelTmux(t, "ptln-test-prompt2")
	opencodeVersion(t, 2)
	args := os.Getenv("OPENCODE_ARGS")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	declareBoundaries(t, boundary{Path: dir, Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	config := filepath.Join(dir, "opencode.json")
	sp := Spec{Label: "opencode", Argv: []string{"opencode"}, Dir: dir, FirstPrompt: "close the books"}
	start := func() error {
		*refused = nil
		_, err := tmuxMerge([]Spec{sp})
		return err
	}
	// No project file, a model the boundary does not allow, and a second model in the file's
	// configuration: each is refused, and opencode is not started.
	for name, c := range map[string]struct{ file, want string }{
		"no file":        {"", "opencode starts on the model its project file names"},
		"another model":  {`{"model": "other/large"}`, "which matches none of the boundary's models"},
		"a second model": {`{"model": "acme/secure-large", "small_model": "other/small"}`, "other/small"},
	} {
		_ = os.Remove(config)
		if c.file != "" {
			_ = os.WriteFile(config, []byte(c.file), 0o600)
		}
		var refusal *boundaryRefusal
		if err := start(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s, in the launch: %v", name, err)
		}
		if _, err := menuDispatchStart(dispatchRequest{prompt: "close the books", dir: dir, engine: "opencode"}); !errors.As(err, &refusal) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s, in the form's start: %v", name, err)
		}
		if _, err := os.Stat(args); err == nil {
			t.Fatalf("%s: opencode was started", name)
		}
	}
	_ = os.WriteFile(config, []byte(`{"model": "acme/secure-large"}`), 0o600)
	if err := start(); err != nil || len(*refused) != 0 {
		t.Fatal(err, *refused)
	}
	if got := waitFile(t, args); got != "--prompt=close the books\n" {
		t.Errorf("opencode was started with %q", got)
	}
	// The form's start is one of the launches the enumeration holds to the boundary's check.
	units := scanLaunchUnits(t)
	for _, name := range []string{"tmux_menu_dispatch_start.go:menuDispatchStart", "tmux_graduate.go:tmuxMergeIdentity"} {
		if u := units[name]; u == nil || !u.asked() || !u.before() {
			t.Errorf("%s is not seen asking the boundary before it starts anything", name)
		}
	}
	if !slices.Contains(engineLaunches, "tmux_graduate.go:tmuxMergeIdentity") {
		t.Error("the launch a first message goes through is not among engineLaunches")
	}
}
