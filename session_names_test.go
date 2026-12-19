package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A name given to a new Codex tab survives close and reopen: it is saved under the tab's
// placeholder key and its conversation id, the saved workspace resumes the conversation under
// the name, and a restore takes the name from the sidecar even when the Label saved with the tab
// lost it. An engine's title escapes do not rename the tab.
func TestCodexTabKeepsItsNameAcrossReopen(t *testing.T) {
	tmuxTestServer(t, "ptln-test-names")
	dir := t.TempDir()
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	// A stand-in engine that keeps setting the terminal title, both ways tmux knows.
	engineScript(t, bin, `while :; do printf '\033]0;codex title\007\033]2;codex\007\033kcodex\033\\'; sleep 0.2; done`)
	launch := time.Now().Add(-time.Minute)
	thread := "01bb0000-0000-7000-8000-000000000002"
	old := chatCodexThreads
	chatCodexThreads = func(time.Time) []codexThread {
		return []codexThread{{ID: thread, Cwd: dir, Started: launch.Add(2 * time.Second)}}
	}
	t.Cleanup(func() { chatCodexThreads = old })
	key := "new-codex-" + strconv.FormatInt(launch.UnixNano(), 10)
	sp := Spec{Label: "codex", Key: key, Engine: "codex", Argv: []string{"fakeengine"}, Dir: dir}
	pane, err := tmuxMerge([]Spec{sp})
	if err != nil {
		t.Fatal(err)
	}
	// The stand-in is not named codex, so the pairing is asked about the spec as the menu reads it.
	sp.Argv = []string{"codex"}
	tagTmuxPane(pane, sp)
	if err := renameMenuSession(tmuxMenuItem{paneID: pane, sessKey: key}, "CODEX Compound"); err != nil {
		t.Fatal(err)
	}
	meta := loadLLMMeta()
	if meta[key].Name != "CODEX Compound" || meta[thread].Name != "CODEX Compound" {
		t.Fatalf("saved under %+v", meta)
	}
	time.Sleep(500 * time.Millisecond) // let the title escapes land
	if out, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{window_name}").Output(); strings.TrimSpace(string(out)) != "CODEX Compound" {
		t.Errorf("the tab is named %q", out)
	}
	specs := tmuxWorkspaceSpecs()
	if len(specs) != 1 || specs[0].Key != thread || specs[0].Label != "CODEX Compound" || strings.Join(specs[0].Argv, " ") != "codex resume "+thread {
		t.Fatalf("saved %+v", specs)
	}

	// The saved Label lost the name (an older build, a retag): the sidecar brings it back.
	specs[0].Label = "codex · proj"
	b, _ := json.Marshal(specs)
	if err := os.WriteFile(workspacePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadWorkspace(); len(got) != 1 || got[0].Label != "CODEX Compound" {
		t.Errorf("restored as %+v", got)
	}
}

// The chat's claim moves a name given under the placeholder to the thread.
func TestCodexClaimCarriesTheName(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	setSessionName("Website", "new-codex-1")
	carrySessionName("new-codex-1", "thread-9")
	setSessionName("Own name", "thread-8")
	carrySessionName("new-codex-1", "thread-8")
	meta := loadLLMMeta()
	if meta["thread-9"].Name != "Website" || meta["thread-8"].Name != "Own name" {
		t.Errorf("%+v", meta)
	}
}
