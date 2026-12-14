package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeLauncher stands in for opening the tab and leaving the task on it, with a claude on PATH
// that is never run.
type fakeLauncher struct {
	opened   []Spec
	openedAt time.Time
	left     map[string]dispatchPending
}

func withFakeLauncher(t *testing.T) *fakeLauncher {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	for _, engine := range []string{"claude", "codex", "gemini", "opencode"} {
		if err := os.WriteFile(filepath.Join(bin, engine), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f := &fakeLauncher{left: map[string]dispatchPending{}}
	open, leave, server, proc := dispatchOpen, dispatchLeave, tmuxServerUp, dispatchProc
	t.Cleanup(func() { dispatchOpen, dispatchLeave, tmuxServerUp, dispatchProc = open, leave, server, proc })
	dispatchProc = func(string) (int, string) { return 4242, "Mon Dec  7 10:00:00 2026" }
	tmuxServerUp = func() bool { return false } // no watcher is started
	dispatchOpen = func(sp Spec) (string, error) {
		f.opened = append(f.opened, sp)
		time.Sleep(2 * time.Millisecond)
		f.openedAt = time.Now()
		return "%42", nil
	}
	dispatchLeave = func(pane string, p dispatchPending) error {
		f.left[pane] = p
		return nil
	}
	return f
}

const dispatchTask = `-fix "the login" bug; rm -rf $(HOME) && echo 'done';`

// A task starts the session `ptln new` would build, and the task is left for its pane: it is on
// no command line, whatever characters it has.
func TestDispatchStartBuildsTheNewSessionSpec(t *testing.T) {
	f := withFakeLauncher(t)
	dir := t.TempDir()
	note, err := menuDispatchStart(dispatchRequest{prompt: "  " + dispatchTask + "\n", dir: dir, engine: "claude", model: "opus-4-8"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.opened) != 1 {
		t.Fatalf("opened %d sessions", len(f.opened))
	}
	sp := f.opened[0]
	if sp.Dir != dir || sp.Argv[0] != "claude" || sp.LaunchModel != "opus-4-8" || !strings.HasPrefix(sp.Key, "new-claude-") {
		t.Errorf("the session: %+v", sp)
	}
	if !strings.HasPrefix(strings.Join(sp.Argv, " "), "claude --model opus-4-8") {
		t.Errorf("its command is not `ptln new claude --model`'s: %q", sp.Argv)
	}
	for _, field := range append([]string{sp.Label, sp.Key, sp.Dir}, sp.Argv...) {
		if strings.Contains(field, "login") {
			t.Errorf("the task is in the session's spec: %q", field)
		}
	}
	left := f.left["%42"]
	if left.Prompt != dispatchTask || left.Label != sp.Label || time.Since(left.At) > time.Minute || left.PID != 4242 || left.Started == "" {
		t.Errorf("the task left for the pane: %+v", left)
	}
	if back, ok := decodeDispatch(left.encode()); !ok || back.Prompt != dispatchTask || strings.ContainsAny(left.encode(), ";$'\" -") {
		t.Errorf("the pane option does not carry the task as it was typed: %q", left.encode())
	}
	if !strings.Contains(note, "started claude in") || !strings.Contains(note, "typed when its prompt is ready") {
		t.Errorf("note: %q", note)
	}
}

// "In a new worktree" is `ptln new --worktree`: the session starts in a worktree of the folder's
// repository, on a branch of its own.
func TestDispatchStartInANewWorktree(t *testing.T) {
	f := withFakeLauncher(t)
	repo := initRepo(t)
	// A first commit: a git older than 2.42 makes no worktree of a repository with none.
	first := exec.Command("git", "commit", "-q", "--allow-empty", "-m", "first")
	first.Dir = repo
	if out, err := first.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v %s", err, out)
	}
	if _, err := menuDispatchStart(dispatchRequest{prompt: "add tests", dir: repo, engine: "claude", worktree: true}); err != nil {
		t.Fatal(err)
	}
	sp := f.opened[0]
	if sp.Dir == repo || !strings.Contains(sp.Label, "⎇task-") || !strings.HasPrefix(dispatchBranch(sp.Dir), "task-") {
		t.Errorf("not in a worktree of its own: dir %q label %q branch %q", sp.Dir, sp.Label, dispatchBranch(sp.Dir))
	}
	// The wait for the prompt is counted from when the tab opened, after the worktree was made.
	if left := f.left["%42"]; left.At.Before(f.openedAt) {
		t.Errorf("the task's time %v is from before its tab opened %v", left.At, f.openedAt)
	}
	if fi, err := os.Stat(filepath.Join(sp.Dir, ".git")); err != nil || fi.IsDir() {
		t.Errorf("%s is not a linked worktree: %v", sp.Dir, err)
	}
	if got := dispatchBranch(filepath.Join(repo, "nowhere", "deep")); got == "" || dispatchBranch(t.TempDir()) != "" {
		t.Errorf("the branch of a folder in the repository %q, and of one in none %q", got, dispatchBranch(t.TempDir()))
	}
	// Outside a repository the worktree is refused, and nothing is opened.
	f.opened = nil
	if _, err := menuDispatchStart(dispatchRequest{prompt: "add tests", dir: t.TempDir(), engine: "claude", worktree: true}); err == nil || !strings.Contains(err.Error(), "a new worktree needs a git repository, and") || strings.Contains(err.Error(), "--worktree") || len(f.opened) != 0 {
		t.Errorf("a worktree outside a repository: %v, opened %d", err, len(f.opened))
	}
}

// What is refused before anything is made or opened: an engine a task cannot be typed into, a
// model the engine cannot take, an empty or oversized task, and a data boundary's rule.
func TestDispatchStartRefusals(t *testing.T) {
	f := withFakeLauncher(t)
	opencodeVersion(t, 1)
	dir := t.TempDir()
	for name, c := range map[string]struct {
		req  dispatchRequest
		want string
	}{
		"gemini":      {dispatchRequest{prompt: "x", dir: dir, engine: "gemini"}, "a task cannot be handed to gemini: gemini's help lists --prompt-interactive for a first message, and partyline has not seen it take one"},
		"goose":       {dispatchRequest{prompt: "x", dir: dir, engine: "goose"}, "goose has no option that takes a first message"},
		"opencode 1":  {dispatchRequest{prompt: "x", dir: dir, engine: "opencode"}, "measured on opencode 2 only, and the installed opencode's version reads as 1"},
		"its model":   {dispatchRequest{prompt: "x", dir: dir, engine: "opencode", model: "acme/large"}, "measured on opencode 2 only"},
		"empty":       {dispatchRequest{prompt: " \n", dir: dir, engine: "claude"}, "a task is one line"},
		"too long":    {dispatchRequest{prompt: strings.Repeat("x", dispatchPromptMax+1), dir: dir, engine: "claude"}, "a task is one line"},
		"bad model":   {dispatchRequest{prompt: "x", dir: dir, engine: "claude", model: "-x"}, "model"},
		"no such dir": {dispatchRequest{prompt: "x", dir: filepath.Join(dir, "gone"), engine: "claude", worktree: true}, "switch Worktree off to start in the folder itself"},
	} {
		if _, err := menuDispatchStart(c.req); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// A boundary that does not allow the engine: refused by the launch check, before the tab.
	home := os.Getenv("HOME")
	repo := initRepo(t)
	t.Setenv("HOME", home)
	if err := boundaryNew("ACME", map[string]string{"--engines": "codex", "--models": "acme/secure-*", "--default-model": "acme/secure-large"}, io.Discard); err != nil {
		t.Skipf("no boundary could be declared here: %v", err)
	}
	if err := boundaryAdd(repo, map[string]string{"--to": "ACME"}, strings.NewReader(""), io.Discard); err != nil {
		t.Skipf("no folder could be put in the boundary here: %v", err)
	}
	_, err := menuDispatchStart(dispatchRequest{prompt: "x", dir: repo, engine: "claude"})
	var refusal *boundaryRefusal
	if !errors.As(err, &refusal) {
		t.Errorf("a boundary that allows only codex let claude start: %v", err)
	}
	if len(f.opened) != 0 {
		t.Errorf("something was opened: %+v", f.opened)
	}
}

// A tab whose process cannot be read gets no task: there would be nothing to tell it from a
// relaunched one.
func TestDispatchStartNeedsThePanesProcess(t *testing.T) {
	f := withFakeLauncher(t)
	dispatchProc = func(string) (int, string) { return 0, "" }
	if _, err := menuDispatchStart(dispatchRequest{prompt: "x", dir: t.TempDir(), engine: "claude"}); err == nil || !strings.Contains(err.Error(), "its process could not be read") || len(f.left) != 0 {
		t.Errorf("err %v, left %v", err, f.left)
	}
}
