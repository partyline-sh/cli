package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// What Partyline itself turns off inside a boundary: its own features that send a repository's
// text to a model or to another session. Each of them asks boundaryOff before it does anything,
// from the moment the boundary exists:
//
//	memory     the capture hook, the overview, the setup offer, the per-prompt refresh, and
//	           writing the map into the repository
//	chat       adding a session to the room, sending from it, and delivering to it
//	disputes   the outside service asked for a second opinion on a disputed finding
//	Slack      delivery of a job's result
//
// What was already on its way when the boundary was declared (the phone, queued deliveries,
// messages already in the room) is boundary_phone.go and boundary_chat.go.
//
// There is no override, as for a launch: to use one of these, edit or remove the boundary.

// boundaryOff is why what is not done for work in dirs, or nil when none of them is in a
// boundary. The error says what was refused, the rule, and the command that shows the rule.
// Where membership cannot be answered (an unreadable boundaries file, a marker with no policy,
// git that cannot be asked, no folder to ask about while boundaries are declared) it is refused.
func boundaryOff(what, feature string, dirs ...string) error {
	asked := false
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		asked = true
		b, err := boundaryFor(dir)
		if err != nil {
			return fmt.Errorf("not %s: %v", what, err)
		}
		if b != nil {
			return fmt.Errorf("not %s: %s is in the boundary %s, and %s is off inside a boundary. `ptln boundary check %s` shows the boundary", what, dir, b.Path, feature, dir)
		}
	}
	if !asked && boundariesDeclared() {
		return fmt.Errorf("not %s: the folder it works in cannot be found, so whether it is in a boundary is unknown. `ptln boundary ls` lists the boundaries", what)
	}
	return nil
}

// chatSelfDirs are the folders the calling session works in: this process's own, the one its
// pane is in now, and last the one partyline recorded for the session (boundary_chat_sender.go).
// A variable so a test can stand in for tmux.
var chatSelfDirs = func() []string {
	dirs := []string{}
	if cwd, err := os.Getwd(); err == nil {
		dirs = append(dirs, cwd)
	}
	pane := chatAncestorPane()
	if pane == "" && os.Getenv("CODEX_THREAD_ID") == "" {
		pane = strings.TrimSpace(os.Getenv("TMUX_PANE")) // inside codex it can name another pane (chat_hook.go)
	}
	if pane != "" {
		if out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_current_path}").Output(); err == nil {
			if dir := strings.TrimRight(string(out), "\r\n"); filepath.IsAbs(dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	keys := chatSelfKeys("")
	if pane != "" {
		keys = append([]string{"pane:" + pane}, keys...)
	}
	if dir := chatRecordedFolder(keys...); dir != "" {
		dirs = append(dirs, dir)
	}
	return dirs
}

// chatOffHere is why the calling session may not use the chat, or nil.
func chatOffHere(what string) error { return boundaryOff(what, "chat", chatSelfDirs()...) }

// jobsNotifyOff is why a run's result is not posted to Slack, or nil. runDir holds the run's
// launch record, which names the repository it ran for.
func jobsNotifyOff(runDir string) error {
	var launch jobsLaunch
	_ = readJobsJSON(filepath.Join(runDir, "launch.json"), &launch)
	return boundaryOff("posting this run's result to Slack", "Slack delivery", launch.Repo)
}
