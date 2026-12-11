package main

import (
	"os"
	"strings"
)

// A pane keeps the conversation id it was launched with, but /resume or /clear inside the engine
// moves it to another conversation without telling tmux. Claude's prompt hook names the
// conversation it is in on every prompt, so the hook records on the pane when that is no longer
// the recorded one, and clears the mark when it is again. The phone is refused the screen,
// history and live stream of a marked pane (remote_screen_access.go).
//
// The mark relies on a resumed session keeping its id: `claude --resume <id>` continues under the
// same session id (its transcript file keeps its name), observed on Claude Code 2.1.337. If a
// later Claude reports a new id after a plain resume, every resumed included pane would be
// marked on its first prompt; that is what to look for if screens are refused after an update.
//
// Known limit: the hook fires on a prompt, so between a /resume and the next prompt the pane is
// not yet marked. Codex has no such hook here and is not covered.
const remotePaneNowOption = "@ptln_session_now"

func remoteNoteHookSession(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	pane := strings.TrimSpace(os.Getenv("TMUX_PANE"))
	if !nativeSessionID(sessionID) || !uiPaneID.MatchString(pane) {
		return
	}
	key, _, now := remotePaneLocalMetadata(pane)
	want := sessionID
	if key == sessionID {
		want = ""
	}
	if !nativeSessionID(key) || now == want {
		return
	}
	// A claude started inside the pane's session inherits TMUX_PANE; only the pane's own engine counts.
	if _, panePid, ok := hookPane(); !ok || hookEnginePid() != panePid {
		return
	}
	if want == "" {
		_ = tmuxCmd("set-option", "-p", "-u", "-t", pane, remotePaneNowOption).Run()
		return
	}
	_ = tmuxCmd("set-option", "-p", "-t", pane, remotePaneNowOption, want).Run()
}
