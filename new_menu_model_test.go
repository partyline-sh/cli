package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// fakeMenuTarget is a focused session for the ctrl-\ menus, with no tmux behind it.
type fakeMenuTarget struct {
	argv           []string
	dir, model     string
	open, reattach *Spec
}

func (f *fakeMenuTarget) ActiveLaunch() ([]string, string, string, string, bool) {
	return f.argv, f.dir, "label", "key1", len(f.argv) > 0
}
func (f *fakeMenuTarget) ActiveMCPs() []string             { return nil }
func (f *fakeMenuTarget) ActiveLaunchModel() string        { return f.model }
func (f *fakeMenuTarget) ActiveThreadInfo() (string, bool) { return "", false }
func (f *fakeMenuTarget) SetActiveThread(string, string)   {}
func (f *fakeMenuTarget) SetPendingOpen(sp Spec)           { f.open = &sp }
func (f *fakeMenuTarget) SetPendingReattach(sp Spec)       { f.reattach = &sp }

// scriptForms answers each popup form in turn with the given keys. A note is dismissed and does
// not use up an answer; a form with no answer left is cancelled. The returned func gives the
// titles and pick lists that were shown.
func scriptForms(t *testing.T, answers ...[]string) func() []formModel {
	t.Helper()
	var shown []formModel
	oldTTY, oldRun := formTerminal, formProgram
	formTerminal = func() bool { return true }
	formProgram = func(model tea.Model) (tea.Model, error) {
		m := formState(model)
		shown = append(shown, m)
		if m.kind == formNote {
			return m, nil
		}
		keys := []string{"esc"}
		if len(answers) > 0 {
			keys, answers = answers[0], answers[1:]
		}
		out, _ := popupPress(m, keys...)
		return out, nil
	}
	t.Cleanup(func() { formTerminal, formProgram = oldTTY, oldRun })
	return func() []formModel { return shown }
}

// fakeEngines puts stand-in programs for the named engines on a PATH that holds nothing else.
func fakeEngines(t *testing.T, bins ...string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in engines are shell scripts")
	}
	dir := t.TempDir()
	for _, b := range bins {
		if err := os.WriteFile(filepath.Join(dir, b), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func fakeModelListing(t *testing.T, models ...string) {
	t.Helper()
	old, oldNotice := listSessionModels, sessionModelNotice
	listSessionModels = func(string) []string { return models }
	sessionModelNotice = func(string) {} // an engine installed on this machine must not print into the test
	t.Cleanup(func() { listSessionModels, sessionModelNotice = old, oldNotice })
}

func TestNewSessionFlowOffersInstalledOpencodeAndGoose(t *testing.T) {
	fakeEngines(t)
	if got, want := newSessionEngines(), []string{"claude", "codex", "gemini", "antigravity"}; !reflect.DeepEqual(got, want) {
		t.Errorf("nothing installed: %v, want %v", got, want)
	}
	fakeEngines(t, "opencode", "goose")
	if got, want := newSessionEngines(), []string{"claude", "codex", "gemini", "antigravity", "opencode", "goose"}; !reflect.DeepEqual(got, want) {
		t.Errorf("both installed: %v, want %v", got, want)
	}
}

// The listing came back empty (slow, failed, or the engine has none): the step still offers the
// default and free text, and never anything that could not be a model id.
func TestModelStepFallsBackWhenTheListingIsEmpty(t *testing.T) {
	fakeModelListing(t)
	if got, want := sessionModelChoices("opencode"), []string{sessionModelDefault, sessionModelTyped}; !reflect.DeepEqual(got, want) {
		t.Errorf("choices = %v, want %v", got, want)
	}
	fakeModelListing(t, "acme/secure-large", "-not-an-id", "acme/secure-small")
	want := []string{sessionModelDefault, sessionModelTyped, "acme/secure-large", "acme/secure-small"}
	if got := sessionModelChoices("opencode"); !reflect.DeepEqual(got, want) {
		t.Errorf("choices = %v, want %v", got, want)
	}
}

func TestPickSessionModel(t *testing.T) {
	fakeModelListing(t, "acme/secure-large", "acme/secure-small")
	for _, tc := range []struct {
		name, tool string
		answers    [][]string
		want       string
		ok         bool
	}{
		{"default is first", "opencode", [][]string{{"1"}}, "", true},
		{"a listed model", "opencode", [][]string{{"4"}}, "acme/secure-small", true},
		{"typed", "claude", [][]string{{"2"}, {"opus", "enter"}}, "opus", true},
		{"typed and refused", "claude", [][]string{{"2"}, {"-x", "enter"}}, "", false},
		{"cancelled at the list", "opencode", [][]string{{"esc"}}, "", false},
		{"cancelled at the id", "opencode", [][]string{{"2"}, {"esc"}}, "", false},
		{"goose has no step", "goose", nil, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shown := scriptForms(t, tc.answers...)
			got, ok := pickSessionModel(tc.tool)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("pickSessionModel = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.ok)
			}
			if tc.tool == "goose" && len(shown()) != 0 {
				t.Errorf("goose was asked for a model: %+v", shown())
			}
			if tc.name == "typed and refused" {
				last := shown()[len(shown())-1]
				if want := `✗ --model "-x" is not a model id: character 1 is '-' (U+002D)`; last.kind != formNote || !strings.Contains(strings.Join(last.body, "\n"), want) {
					t.Errorf("the refusal was not shown: %+v", last)
				}
			}
		})
	}
}

// The whole flow: a model flag typed into "custom flags" AND a picked model. The picked model
// wins, and the argv names exactly one model.
func TestNewSessionFlowPickedModelWinsOverCustomFlag(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fakeEngines(t, "codex")
	fakeModelListing(t)
	dir := t.TempDir()
	scriptForms(t,
		[]string{"2"},                // engine: codex
		[]string{"2"},                // model: type an id
		[]string{testModel, "enter"}, // the id
		[]string{"4"},                // permissions: custom…
		[]string{"-m other --full-auto", "enter"}, // custom flags, with a model flag
		[]string{"enter"},                         // directory: the default
		[]string{"enter"},                         // worktree: skip
	)
	mx := &fakeMenuTarget{}
	newSessionFlow(mx, dir)
	if mx.open == nil {
		t.Fatal("nothing was queued to open")
	}
	if want := []string{"codex", "-m", testModel, "--full-auto"}; !reflect.DeepEqual(mx.open.Argv, want) || mx.open.LaunchModel != testModel {
		t.Fatalf("queued argv %v model %q, want %v", mx.open.Argv, mx.open.LaunchModel, want)
	}
}

// "default model" and no model flag typed: the launch is exactly what it was before the step existed.
func TestNewSessionFlowDefaultModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fakeEngines(t, "codex")
	fakeModelListing(t)
	scriptForms(t, []string{"2"}, []string{"1"}, []string{"1"}, []string{"enter"}, []string{"enter"})
	mx := &fakeMenuTarget{}
	newSessionFlow(mx, t.TempDir())
	if mx.open == nil || !reflect.DeepEqual(mx.open.Argv, []string{"codex"}) || mx.open.LaunchModel != "" {
		t.Fatalf("queued %+v", mx.open)
	}
}

// "default model" picked, a model flag typed into custom flags: the typed model is the session's
// model and is recorded as such.
func TestNewSessionFlowTypedModelFlagIsRecorded(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fakeEngines(t, "codex")
	fakeModelListing(t)
	scriptForms(t, []string{"2"}, []string{"1"}, []string{"4"}, []string{"--full-auto -m gpt-5", "enter"}, []string{"enter"}, []string{"enter"})
	mx := &fakeMenuTarget{}
	newSessionFlow(mx, t.TempDir())
	if want := []string{"codex", "-m", "gpt-5", "--full-auto"}; mx.open == nil || !reflect.DeepEqual(mx.open.Argv, want) || mx.open.LaunchModel != "gpt-5" {
		t.Fatalf("queued %+v, want argv %v recorded on gpt-5", mx.open, want)
	}
}

// A model picked, and custom flags that set a model some way partyline cannot manage: refused,
// with the reason, before a worktree is made.
func TestNewSessionFlowRefusesAnUnmanagedModelFlag(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	git, _ := exec.LookPath("git")
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	if out, err := exec.Command(git, "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	fakeEngines(t, "codex")
	fakeModelListing(t)
	shown := scriptForms(t, []string{"2"}, []string{"2"}, []string{testModel, "enter"}, []string{"4"},
		[]string{"-c model=other", "enter"}, []string{"enter"}, []string{"spike", "enter"})
	mx := &fakeMenuTarget{}
	newSessionFlow(mx, repo)
	if mx.open != nil {
		t.Fatalf("a refused launch was queued: %+v", mx.open)
	}
	last := shown()[len(shown())-1]
	want := "✗ --model " + testModel + " cannot be set for codex: its command already sets a model in a way partyline cannot manage (config override model)"
	if last.kind != formNote || strings.Join(last.body, "\n") != want {
		t.Errorf("refusal shown = %+v, want %q", last.body, want)
	}
	if out, _ := exec.Command(git, "-C", repo, "worktree", "list").Output(); strings.Count(strings.TrimSpace(string(out)), "\n") != 0 {
		t.Errorf("a worktree was made for a refused launch:\n%s", out)
	}
}

// The popup says what it is waiting for while an engine lists its models.
func TestModelStepSaysItIsListing(t *testing.T) {
	fakeModelListing(t, "acme/secure-large")
	var said []string
	old := sessionModelNotice
	sessionModelNotice = func(line string) { said = append(said, line) }
	t.Cleanup(func() { sessionModelNotice = old })

	fakeEngines(t, "claude", "opencode")
	sessionModelChoices("claude") // has no listing command: nothing to wait for
	if len(said) != 0 {
		t.Errorf("claude: %v", said)
	}
	sessionModelChoices("opencode")
	if len(said) != 1 || said[0] != "  listing opencode models…" {
		t.Errorf("opencode: %v", said)
	}
}

// Cancelling at the model step unwinds the flow: nothing is started.
func TestNewSessionFlowCancelAtModel(t *testing.T) {
	fakeEngines(t, "codex")
	fakeModelListing(t)
	scriptForms(t, []string{"2"}, []string{"esc"})
	mx := &fakeMenuTarget{}
	newSessionFlow(mx, t.TempDir())
	if mx.open != nil {
		t.Fatalf("a cancelled flow queued %+v", mx.open)
	}
}

// The keep-going reattach restarts the session; it must come back on the model it was started on.
func TestKeepGoingReattachKeepsTheModel(t *testing.T) {
	for _, tc := range []struct{ name, paneModel string }{
		{"the pane's spec carries the model", "opus"},
		{"the pane was tagged by a build without the field: read from its argv", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			scriptForms(t, []string{"0", "enter"}, []string{"y"}) // disarm, then confirm the restart
			mx := &fakeMenuTarget{argv: []string{"claude", "--model", "opus", "--resume", "s1"}, dir: t.TempDir(), model: tc.paneModel}
			keepGoingToggleMenu(mx)
			if mx.reattach == nil {
				t.Fatal("no reattach was queued")
			}
			if got := mx.reattach; got.LaunchModel != "opus" || !reflect.DeepEqual(got.Argv[:4], []string{"claude", "--model", "opus", "--continue"}) {
				t.Fatalf("reattach = model %q argv %v", got.LaunchModel, got.Argv)
			}
		})
	}
}

// A worktree fork is a new session of the same engine; it starts on the parent's model.
func TestWorktreeForkKeepsTheModel(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for _, tc := range []struct{ name, paneModel string }{
		{"the pane's spec carries the model", testModel},
		{"read from the pane's argv", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			repo := t.TempDir()
			for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"}} {
				if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			scriptForms(t, []string{"spike", "enter"}, []string{"n"}) // worktree name; carry uncommitted work? no
			mx := &fakeMenuTarget{argv: []string{"opencode", "-m", testModel, "--session", "ses_1"}, dir: repo, model: tc.paneModel}
			wtForkFlow(mx, repo)
			if mx.open == nil {
				t.Fatal("no fork was queued")
			}
			if got := mx.open; got.LaunchModel != testModel || !reflect.DeepEqual(got.Argv, []string{"opencode", "-m", testModel}) || got.Dir == repo {
				t.Fatalf("fork = model %q argv %v dir %s", got.LaunchModel, got.Argv, got.Dir)
			}
		})
	}
}
