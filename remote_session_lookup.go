package main

import (
	"errors"
	"strings"
)

var errRemoteAmbiguous = errors.New("session_open refused: ambiguous conversation identity; inspect with ptln remote access")

func remoteSessionPanes() map[string]string {
	panes := map[string]string{}
	ambiguous := map[string]bool{}
	for _, row := range remoteSessionInventory() {
		id := remoteRowID(row)
		if id == "" || remoteRowAccess(row) != nil {
			continue
		}
		if panes[id] != "" {
			ambiguous[id] = true
		}
		panes[id] = row["pane"]
	}
	for id := range ambiguous {
		panes[id] = "ambiguous"
	}
	return panes
}

// Local callers retain the original lookup; phone authorization uses qualified ids.
func remotePaneForKey(key string) string {
	out, err := tmuxCmd("list-panes", "-s", "-t", "="+tmuxSessionName, "-F", "#{pane_id}\t#{@ptln_key}").Output()
	if err != nil {
		return ""
	}
	found := ""
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.SplitN(line, "\t", 2)
		if len(f) == 2 && f[1] == key && remoteSessionPane.MatchString(f[0]) {
			found = f[0]
		}
	}
	return found
}

func remoteManagedSession(pane, key string) (Spec, bool) {
	if !remoteSessionPane.MatchString(pane) || key == "" {
		return Spec{}, false
	}
	sp, ok := paneSpec(pane)
	if !ok || sp.Key != key {
		return Spec{}, false
	}
	return sp, remoteSessionPanes()[remoteConversationID(sp.Engine, key)] == pane
}
