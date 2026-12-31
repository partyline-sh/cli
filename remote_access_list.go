package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// remoteAccessList prints one line for each thing that can be turned on:
// state, kind, title, folder, where it is open, then the id to use with on and off.
// It tags no pane. It drops grants of shells that no longer exist, and writes only then.
func remoteAccessList(out io.Writer) error {
	if live := remoteLiveTerminalIDs(); live != nil {
		if err := updateRemoteLists(func(included, excluded []string) ([]string, []string) {
			return remotePruneShellGrants(included, live), excluded
		}); err != nil {
			return err
		}
	}
	s, err := loadSettings()
	if err != nil {
		return err
	}
	const shell = " (whole account, every paired phone)"
	lines := map[string][4]string{ // id → kind, title, folder, where
		"chat": {"switch"}, "loops": {"switch"}, "jobs": {"switch"},
		"terminal:new": {"shell creation" + shell}, "phone:new": {"shell creation" + shell},
	}
	for _, id := range s.RemoteIncluded {
		if _, known := lines[id]; known {
			continue
		}
		kind := "conversation"
		if remoteShellGrant(id) {
			kind = "shell" + shell
		}
		lines[id] = [4]string{kind, "", "", "not open"}
	}
	all, _, _ := loadLauncherSnapshot()
	for _, session := range all {
		if id := remoteConversationID(session.Tool, session.ID); id != "" && !isAgentSession(session) {
			lines[id] = [4]string{"conversation", session.Title, filepath.Base(session.Cwd), "closed"}
		}
	}
	panes, _ := remoteAccessPanes()
	for _, row := range remoteSessionInventory() {
		if row["session"] != tmuxSessionName {
			continue
		}
		where, pane := "pane "+row["pane"], accessPane{}
		for _, p := range panes {
			if p.pane == row["pane"] {
				where, pane = "tab "+p.tab+" pane "+p.pane, p
			}
		}
		id, kind := remoteRowID(row), "conversation"
		legacy := ""
		if sp, ok := decodePaneSpec(pane.spec); ok && row["key"] == "" {
			if legacy = remoteConversationID(sp.Engine, pane.key); legacy != "" && !pane.legacy(legacy) {
				legacy = ""
			}
		}
		switch {
		case pane.ownScreen():
			id, kind = "-", "Partyline screen (use the chat or loops switch)"
		case legacy != "" && pane.panes == 1:
			id, where = legacy, where+", tagged by an older Partyline: turn it on to record it"
		case legacy != "":
			id, where = legacy, "tab "+pane.tab+", tagged by an older Partyline: close and reopen it"
		case row["detected"] == "true":
			kind = "conversation in a shell"
		case declaredShell(row["engine"]):
			kind = "shell" + shell
			if id == "" {
				id = "terminal:" + row["pane"] // turning it on gives the pane a stable id
			}
		}
		if id == "" {
			id = "-"
			where += ", no stable id yet"
		}
		key := id
		if id == "-" {
			key = "-" + row["pane"]
		}
		lines[key] = [4]string{kind, row["title"], filepath.Base(row["folder"]), where}
	}
	for _, session := range phoneTerminalRows() {
		lines["phone:"+session.ID] = [4]string{"phone terminal" + shell, session.Title, "", ""}
	}
	ordered := make([]string, 0, len(lines))
	for id := range lines {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	for _, id := range ordered {
		state, l := "off", lines[id]
		if slices.Contains(s.RemoteIncluded, id) {
			state = "on"
		}
		if strings.HasPrefix(id, "-") {
			id = "-"
		}
		for i := range l {
			if l[i] == "" || l[i] == "." {
				l[i] = "-"
			}
		}
		fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%s\n", state, l[0], l[1], l[2], l[3], id)
	}
	if remoteAccessNothingChosen() {
		fmt.Fprintln(out, remoteAccessUpgradeText)
	}
	return nil
}
