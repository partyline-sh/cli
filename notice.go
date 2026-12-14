package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Notices: something the person has to be told, from a process that has no screen of its own.
//
// A session that was not started, or a state file that was set aside, is found by a hook, a popup
// or a restore that runs before any client is attached. stderr is gone by the time tmux draws,
// and display-message needs a client. So the message is queued as a file, and shown in a tmux
// window of its own that prints every queued notice and then leaves a shell: it is there when
// the person attaches, and it stays until they close it.

func noticesDir() string { return filepath.Join(stateDir(), "notices") }

// postNotice queues one message. The same text already waiting is not queued twice.
func postNotice(text string) {
	text = strings.TrimSpace(text)
	if text == "" || os.MkdirAll(noticesDir(), 0o700) != nil {
		return
	}
	for _, f := range pendingNotices() {
		if b, err := os.ReadFile(f); err == nil && strings.TrimSpace(string(b)) == text {
			return
		}
	}
	name := fmt.Sprintf("%d-%d.txt", time.Now().UnixNano(), os.Getpid())
	_ = os.WriteFile(filepath.Join(noticesDir(), name), []byte(text+"\n"), 0o600)
}

func pendingNotices() []string {
	files, _ := filepath.Glob(filepath.Join(noticesDir(), "*.txt"))
	sort.Strings(files)
	return files
}

// showNotices opens the window that prints the queued notices, and reports its target. With
// create it starts the tmux session when there is none (the window then doubles as the shell a
// bare start needs); without, it does nothing unless a session is already up. A variable so a
// test can keep notice windows out of the server it is counting panes on.
var showNotices = func(create bool) (string, bool) {
	files := pendingNotices()
	if len(files) == 0 {
		return "", false
	}
	have := tmuxCmd("has-session", "-t", tmuxSessionName).Run() == nil
	if !have && !create {
		return "", false
	}
	var text strings.Builder
	text.WriteString("ptln has something to tell you:\n\n")
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			text.WriteString("  • " + strings.TrimSpace(string(b)) + "\n\n")
		}
	}
	text.WriteString("This is an ordinary shell; close it when you have read the above.\n")
	page := filepath.Join(noticesDir(), fmt.Sprintf("showing-%d", time.Now().UnixNano()))
	if os.WriteFile(page, []byte(text.String()), 0o600) != nil {
		return "", false
	}
	home, _ := os.UserHomeDir()
	args := []string{"new-window", "-d", "-P", "-F", "#{window_id}", "-t", tmuxSessionName + ":", "-n", "partyline notice", "-c", tmuxDir(home)}
	if !have {
		args = []string{"new-session", "-d", "-P", "-F", "#{window_id}", "-s", tmuxSessionName, "-n", "partyline notice", "-c", tmuxDir(home)}
	}
	// The page is removed by the window that printed it, so a window that never ran loses nothing.
	args = append(args, "--", "sh", "-c", `cat "$1"; rm -f "$1"; exec "${SHELL:-/bin/sh}"`, "sh", page)
	out, err := tmuxCmd(tmuxLiteralArgs(args)...).Output()
	if err != nil {
		_ = os.Remove(page)
		return "", false
	}
	for _, f := range files {
		_ = os.Remove(f)
	}
	return strings.TrimSpace(string(out)), true
}
