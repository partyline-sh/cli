package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// `ptln _tray-focus <pane>`: the tray's session rows. It switches Partyline's tmux window to the
// session's pane, as picking its row in the ctrl-\ menu does, and prints "shown" when a terminal
// is attached to show it, or "detached" when none is, so the tray opens the session manager.
// Only a pane of Partyline's own session is accepted.

var trayPaneID = regexp.MustCompile(`^%[0-9]+$`)

func trayFocusMain(args []string) {
	if len(args) != 1 || !trayPaneID.MatchString(args[0]) {
		fatal(fmt.Errorf("usage: ptln _tray-focus %%<pane>"))
	}
	pane := args[0]
	found := false
	for _, it := range tmuxMenuItems() {
		if it.paneID == pane {
			found = true
			break
		}
	}
	if !found {
		fmt.Println("detached")
		os.Exit(1)
	}
	if err := tmuxFocus(pane); err != nil {
		fatal(err)
	}
	out, _ := tmuxCmd("list-clients", "-t", tmuxSessionName).Output()
	if strings.TrimSpace(string(out)) == "" {
		fmt.Println("detached")
		return
	}
	fmt.Println("shown")
}
