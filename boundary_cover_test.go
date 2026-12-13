package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// Coverage is honest about time: declaring a boundary lists the sessions already running, a
// session started afterwards is covered, and a worktree made after that start flips it to
// "restart needed" and raises one notice.
func TestRunningSessionsAreCoveredOnlyFromTheirStart(t *testing.T) {
	onMac(t)
	t.Setenv("HOME", t.TempDir())
	parent := realDir(t, t.TempDir(), "work")
	repo, outside := realDir(t, parent, "secure"), realDir(t, parent, "notes")
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "commit", "-q", "--allow-empty", "-m", "init")
	claude := Spec{Label: "claude · notes", Key: "ses_c1", Argv: []string{"claude"}, Dir: outside}
	sessions := []runningSession{
		{pane: "%1", key: "ses_c1", spec: claude},
		{pane: "%2", key: "ses_g1", spec: Spec{Label: "gemini · notes", Key: "ses_g1", Argv: []string{"gemini"}, Dir: outside}},
		{pane: "%3", spec: Spec{Label: "shell", Argv: []string{"zsh"}, Dir: outside}},
	}
	runningSessions = func() []runningSession { return sessions }
	t.Cleanup(func() { runningSessions = func() []runningSession { return nil } })

	out, errText := runBoundary("", "add", repo, "--engines", "claude", "--models", "acme/secure-*")
	listed := "Running sessions the boundaries are not kept from (the read block is set when a session starts):\n" +
		"  \"claude · notes\" (ses_c1)  restart needed: it was started before a boundary was declared, or by a partyline that set no read block\n" +
		"  \"gemini · notes\" (ses_g1)  not blocked: this engine has no read block Partyline can set\n" +
		"To restart one: " + restartAdvice + ".\n"
	if errText != "" || !strings.HasSuffix(out, listed) {
		t.Fatalf("add:\n got %s %s\nwant it to end %s", out, errText, listed)
	}
	if out, errText = runBoundary("", "edit", repo, "--label", "secure work"); errText != "" || !strings.HasSuffix(out, listed) {
		t.Fatalf("edit: %s %s", out, errText)
	}

	// Restarted: the pane records what was kept from it.
	_, cover, err := withReadBlock(claude, claude.Argv)
	if err != nil {
		t.Fatal(err)
	}
	sessions[0].cover = cover
	if state, detail, _ := sessions[0].coverage(); state != "covered" || detail != "" {
		t.Fatalf("after a restart: %s %s", state, detail)
	}
	notice := coverNotice()
	notice()
	if n := len(pendingNotices()); n != 0 {
		t.Fatalf("%d notices while every blocked session is covered", n)
	}

	tree := filepath.Join(parent, "secure-fix")
	gitIn(t, repo, "worktree", "add", "-q", tree)
	if state, detail, _ := sessions[0].coverage(); state != "restart needed" || detail != tree+" appeared after it was started" {
		t.Fatalf("after a new worktree: %s %s", state, detail)
	}
	check, _ := runBoundary("", "check", outside)
	for _, want := range []string{
		"  claude       blocked: interactive sessions, headless runs and the loop builder, in the permission modes default and bypassPermissions",
		"  codex        blocked: interactive sessions, the loop builder, reviewers and the arbiter. Jobs: refused while a boundary exists.",
		"Codex sessions started while a boundary exists run under Partyline's permission profile instead of your sandbox setting. The profile does not open partyline's chat folder",
		"  gemini       not blocked: this engine has no read block Partyline can set\n",
		readBlockNotCovered,
		"Sessions outside a boundary now run with Claude's sandbox on.",
		"Kept from them (a session inside a boundary keeps its own):\n  " + repo + "\n  " + tree + "\n  " + indexKept() + "\n  " + mcpKept() + "\n" + readBlockHandCopies,
		"A copy of a boundary's files made by hand (cp, rsync, a clone) is not known in advance",
		"Running sessions:\n  \"claude · notes\" (ses_c1)  restart needed: " + tree + " appeared after it was started\n  \"gemini · notes\" (ses_g1)  not blocked: this engine has no read block Partyline can set\n",
	} {
		if !strings.Contains(check, want) {
			t.Errorf("check does not say %q:\n%s", want, check)
		}
	}
	if strings.Contains(check, "shell") {
		t.Errorf("check lists a shell:\n%s", check)
	}
	// One notice, however often the watcher asks.
	for i := 0; i < 3; i++ {
		notice = coverNotice() // a new watcher asks at once
		notice()
	}
	if n := len(pendingNotices()); n != 1 {
		t.Fatalf("%d notices for one new worktree, want one", n)
	}
}

// The not-covered list, in the words the brief fixes.
func TestReadBlockSaysWhatItDoesNotCover(t *testing.T) {
	want := "Not covered: what an MCP server does (it is its own process, outside the engine's sandbox: an allowed server can read files and send on whatever a session gives it), sessions not started by Partyline, and sessions already running. "
	if !strings.HasPrefix(readBlockNotCovered, want) {
		t.Errorf("readBlockNotCovered = %q", readBlockNotCovered)
	}
}
