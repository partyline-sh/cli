package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Claude's session id reaches partyline through its prompt hook. A pane started on a chosen model
// under a placeholder key hands that model to the id, so the session can be reopened on it later.
//
// The link has to be exact. PARTYLINE_SESSION_KEY and TMUX_PANE alone are not: a `claude` started
// INSIDE the pane's session (by the agent, or by a person in a shell tool) inherits both and has
// a session id of its own, and binding that id would give the pane's model to a session partyline
// never started. So the hook's own engine process must BE the pane's process: tmux starts the
// engine as the pane command (panelEngine execs it), so the nearest engine above the hook has the
// pane's pid for the pane's session, and a different pid for anything nested.
//
// Known limit: if the pane's process is a wrapper that starts claude as a child instead of
// exec'ing it, no pid matches and nothing is bound. That session then reopens with no model.

// hookPane is the Spec and process id of the pane named by TMUX_PANE: one tmux call. It is only
// a candidate; hookEnginePid decides whether this hook belongs to it. A variable so tests can
// stand in for tmux.
var hookPane = func() (Spec, int, bool) {
	pane := strings.TrimSpace(os.Getenv("TMUX_PANE"))
	if !uiPaneID.MatchString(pane) {
		return Spec{}, 0, false
	}
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}\t#{@ptln_spec}").Output()
	if err != nil {
		return Spec{}, 0, false
	}
	return parseHookPane(string(out))
}

// parseHookPane reads `pane_pid<TAB>spec`.
func parseHookPane(line string) (Spec, int, bool) {
	f := strings.SplitN(strings.TrimSpace(line), "\t", 2)
	if len(f) != 2 {
		return Spec{}, 0, false
	}
	pid, err := strconv.Atoi(f[0])
	sp, ok := decodePaneSpec(strings.TrimSpace(f[1]))
	return sp, pid, ok && err == nil && pid > 0
}

// hookEnginePid is the pid of the nearest claude process above this one, 0 when there is none.
// It walks the real process table (engineAncestor); a variable only so a test can count calls.
var hookEnginePid = func() int {
	pid, engine := engineAncestor()
	if engine != "claude" {
		return 0
	}
	return pid
}

// bindHookSession records sessionID on the model of the pane it runs in. It does nothing unless
// every part of the link holds: the pane key partyline put in the environment is a placeholder,
// the id is a session id, the pane carries that same key, is a claude session and was started on
// a model, and this hook's engine process is that pane's own process.
//
// The cheap checks come first. A pane started on no model, which is most panes, stops at the one
// tmux call and never walks the process table; a session already recorded on this model stops at
// a file read. A record that names a different model is replaced.
func bindHookSession(sessionID string) {
	key := strings.TrimSpace(os.Getenv("PARTYLINE_SESSION_KEY"))
	sessionID = strings.TrimSpace(sessionID)
	if !placeholderKey(key) || !nativeSessionID(sessionID) {
		return
	}
	sp, panePid, ok := hookPane()
	if !ok || sp.Key != key || sp.LaunchModel == "" || len(sp.Argv) == 0 || filepath.Base(sp.Argv[0]) != "claude" {
		return
	}
	if launchModelOf(sessionID) == sp.LaunchModel {
		return
	}
	if hookEnginePid() != panePid {
		return // a claude nested inside the pane's session: not the session partyline started
	}
	if err := setLaunchModel(sessionID, sp); err != nil {
		postNotice("the model of " + specName(sp) + " could not be recorded (" + err.Error() + "); reopened from the picker it will start on its engine's default")
	}
}
