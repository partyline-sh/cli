package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The rule that tells the person ending an engine from an engine ending on its own.
func TestEngineExitIntended(t *testing.T) {
	for _, c := range []struct {
		status, signal int
		screen         string
		want           bool
	}{
		{0, 0, "bye", true},
		{0, 0, "\n🎉 Update ran successfully! Please restart Codex.\n", false},
		{0, 0, "Relaunch Codex to reconnect.", false},
		{1, 0, "", false},
		{0, 9, "", false},
	} {
		if got := engineExitIntended(c.status, c.signal, c.screen); got != c.want {
			t.Errorf("status %d signal %d %q: %v", c.status, c.signal, c.screen, got)
		}
	}
	if w := engineExitWords("codex", 2, 0); w != "codex exited (code 2)" {
		t.Error(w)
	}
}

// engineScript writes a stand-in engine on PATH. It lives a second first: remain-on-exit is set
// just after the pane is made.
func engineScript(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "fakeengine"), []byte("#!/bin/sh\nsleep 1\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// openEngine opens a session pane the way a restore does and waits for its engine to exit.
func openEngine(t *testing.T, sp Spec) string {
	t.Helper()
	pane, err := tmuxMerge([]Spec{sp})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if out, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_dead}").Output(); strings.TrimSpace(string(out)) == "1" {
			return pane
		}
	}
	t.Fatalf("the engine in %s did not exit", pane)
	return ""
}

func paneAlive(pane string) bool {
	out, _ := tmuxCmd("list-panes", "-s", "-t", tmuxSessionName, "-F", "#{pane_id}").Output()
	return strings.Contains(" "+strings.Join(strings.Fields(string(out)), " ")+" ", " "+pane+" ")
}

// An engine that updates itself and exits keeps its tab: the pane stays, shows the prompt, is
// still in the saved workspace, and ⏎ (tmuxResumePane) starts the same conversation on the
// binary now on PATH. One the person ends closes as before.
func TestEngineExitKeepsTheTabAndResumes(t *testing.T) {
	tmuxTestServer(t, "ptln-test-engine-exit")
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	marks := t.TempDir()
	engineExitPrompt = func(pane, words, last string) []string {
		return []string{"sh", "-c", "printf '%s' \"$2\" > " + filepath.Join(marks, "last") + "; printf '%s' \"$1\" > " + filepath.Join(marks, "prompt") + "; sleep 30", "sh", words, last}
	}
	t.Cleanup(func() {
		engineExitPrompt = func(pane, words, last string) []string {
			return []string{selfExe(), "_engine-exited", pane, words, last}
		}
	})
	// Something to keep the session up while the panes under test come and go.
	if _, err := tmuxMerge([]Spec{{Label: "keep", Key: "keep-1", Argv: []string{"sleep", "60"}, Dir: bin}}); err != nil {
		t.Fatal(err)
	}

	engineScript(t, bin, `echo "🎉 Update ran successfully! Please restart Codex."; exit 0`)
	conv := "01aa0000-0000-7000-8000-000000000001"
	sp := Spec{Label: "CODEX Compound", Key: conv, Engine: "codex", Argv: []string{"fakeengine", "resume", conv}, Dir: bin}
	pane := openEngine(t, sp)
	tmuxPaneDied(pane)
	expectFile(t, filepath.Join(marks, "prompt"), "codex exited (code 0)")
	if !paneAlive(pane) {
		t.Fatal("the pane closed after an update")
	}
	saved := false
	for _, s := range tmuxWorkspaceSpecs() {
		saved = saved || s.Key == conv && s.Label == "CODEX Compound"
	}
	if !saved {
		t.Fatalf("the exited session left the workspace: %+v", tmuxWorkspaceSpecs())
	}

	// The update installed a new engine: ⏎ runs it, on the same conversation.
	engineScript(t, bin, `echo "$@" > `+filepath.Join(marks, "v2")+`; sleep 30`)
	if err := tmuxResumePane(pane); err != nil {
		t.Fatal(err)
	}
	expectFile(t, filepath.Join(marks, "v2"), "resume "+conv)
	if out, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{window_name}|#{@ptln_exit_prompt}").Output(); strings.TrimSpace(string(out)) != "CODEX Compound|" {
		t.Errorf("after the resume: %q", out)
	}

	// A crash keeps the tab too.
	engineScript(t, bin, `echo "Error: cannot open the conversation" >&2; exit 2`)
	crashed := openEngine(t, Spec{Label: "crash", Key: "crash-1", Engine: "claude", Argv: []string{"fakeengine"}, Dir: bin})
	tmuxPaneDied(crashed)
	expectFile(t, filepath.Join(marks, "prompt"), "claude exited (code 2)")
	expectFile(t, filepath.Join(marks, "last"), "Error: cannot open the conversation")

	// /exit: status 0, no update on the screen. The pane closes, as before.
	engineScript(t, bin, `echo bye; exit 0`)
	ended := openEngine(t, Spec{Label: "ended", Key: "ended-1", Engine: "claude", Argv: []string{"fakeengine"}, Dir: bin})
	tmuxPaneDied(ended)
	if paneAlive(ended) {
		t.Error("an engine the person ended kept its pane")
	}
}

// The prompt keeps the end of the engine's screen, without tmux's own line or control characters.
func TestEngineLastLines(t *testing.T) {
	got := engineLastLines("old\n\na\nb\n  c  \nError: \x1b[31mno\nPane is dead (status 1, now)\n\n")
	if want := "a\nb\nc\n" + termSafe("Error: \x1b[31mno"); got != want || strings.Contains(got, "\x1b") {
		t.Errorf("%q, want %q", got, want)
	}
	if got := engineLastLines("\n\n"); got != "" {
		t.Errorf("empty screen: %q", got)
	}
}

// The conf keeps engines' title escapes off the tab names and hooks pane deaths.
func TestTmuxConfKeepsNamesAndHooksExits(t *testing.T) {
	conf := tmuxConf()
	for _, want := range []string{"setw -g allow-rename off", "set-hook -g pane-died", "tmux --pane-died #{pane_id}"} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf lacks %q", want)
		}
	}
}

// A Codex under its launch placeholder resumes its paired thread; a Claude under one continues.
func TestResumableSpec(t *testing.T) {
	launch := time.Now().Add(-time.Hour)
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	old := chatCodexThreads
	chatCodexThreads = func(time.Time) []codexThread {
		return []codexThread{{ID: "thread-held", Cwd: dir, Started: launch.Add(time.Second)}, {ID: "thread-2", Cwd: dir, Started: launch.Add(2 * time.Second)}}
	}
	t.Cleanup(func() { chatCodexThreads = old })
	key := "new-codex-" + strconv.FormatInt(launch.UnixNano(), 10)
	setSessionName("CODEX Website", key)
	sp := resumableSpec(Spec{Key: key, Argv: []string{"codex"}, Dir: dir}, map[string]bool{"thread-held": true})
	if sp.Key != "thread-2" || strings.Join(sp.Argv, " ") != "codex resume thread-2" {
		t.Errorf("codex: %+v", sp)
	}
	if loadLLMMeta()["thread-2"].Name != "CODEX Website" {
		t.Error("the name did not follow the thread")
	}
	if c := resumableSpec(Spec{Key: "new-claude-1", Argv: []string{"claude"}}, nil); strings.Join(c.Argv, " ") != "claude --continue" {
		t.Errorf("claude: %v", c.Argv)
	}
}

// expectFile waits for path to hold want.
func expectFile(t *testing.T, path, want string) {
	t.Helper()
	read := func() string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
	waitFor(t, 5*time.Second, func() bool { return read() == want })
	if got := read(); got != want {
		t.Fatalf("%s: %q, want %q", filepath.Base(path), got, want)
	}
}
