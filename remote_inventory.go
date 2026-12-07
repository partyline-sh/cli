package main

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

// Local metadata inventory. Phone exports must filter it before returning any row.
func remoteSessionInventory() []map[string]string { return remotePaneInventory("") }

func remotePaneInventory(pane string) []map[string]string {
	rows := []map[string]string{}
	format := "#{pane_id}\t#{window_id}\t#{?@ptln_key,#{@ptln_key},#{@ptln_terminal_id}}\t#{pane_current_path}\t#{@ptln_spec}\t#{pane_width}\t#{pane_height}\t#{pane_pid}\t#{pane_tty}"
	paneSession, paneLine := "", ""
	if pane != "" {
		if !remoteSessionPane.MatchString(pane) {
			return rows
		}
		out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{session_name}\t"+format).Output()
		if err != nil {
			return rows
		}
		parts := strings.SplitN(string(out), "\t", 2)
		if len(parts) != 2 {
			return rows
		}
		paneSession, paneLine = parts[0], parts[1]
	}
	// Contractors live outside ptln; both sessions form the authorized pane inventory.
	// Exact targets prevent tmux's prefix matching from exposing unrelated sessions.
	for _, session := range []string{tmuxSessionName, contractorSession()} {
		var out []byte
		if pane != "" {
			if paneSession != session {
				continue
			}
			out = []byte(paneLine)
		} else {
			var err error
			out, err = tmuxCmd("list-panes", "-s", "-t", "="+session+":", "-F", format).Output()
			if err != nil {
				continue
			}
		}
		for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			f := strings.Split(line, "\t")
			if len(f) == 9 && (pane == "" || f[0] == pane) {
				// Format expansion inherits window options on upgraded servers.
				// Phone identity uses only options stored on this exact pane.
				var now string
				f[2], f[4], now = remotePaneLocalMetadata(f[0])
				sp, _ := decodePaneSpec(f[4])
				row := map[string]string{"pane": f[0], "width": f[5], "height": f[6], "window": f[1], "key": f[2], "engine": sp.Engine, "session": session, "folder": f[3], "started": sp.Dir}
				if now != "" && now != f[2] {
					row["moved"] = "true"
				}
				if declaredShell(sp.Engine) {
					if session == tmuxSessionName {
						row["terminalTarget"] = "pane:" + f[7] + ":" + f[8]
					}
					agent, err := detectPaneAgent(f[7], f[8])
					if errors.Is(err, errAgentAmbiguous) {
						row["ambiguous"] = "true"
					} else if err != nil {
						row["detectionUnavailable"] = "true"
					} else if agent != nil {
						row["engine"], row["detected"], row["agentTarget"] = agent.engine, "true", agent.target()
						row["detectedID"] = remoteConversationID(agent.engine, detectedSessionID(agent))
						for _, arg := range agent.process.argv {
							if arg == "--fork-session" {
								row["detectedID"] = ""
							}
						}
						if agent.process.identityUnavailable {
							row["identityUnavailable"] = "true"
						}
					}
				}
				row["title"] = remoteRowTitle(row, sp.Label)
				rows = append(rows, row)
			}
		}
	}
	return rows
}

// A row's title is this pane's own: the label Partyline recorded on it, else its own engine and
// its own folder name. Never the window's name, which is built from every pane in the window
// and so carries the labels of neighbours that are not included.
func remoteRowTitle(row map[string]string, label string) string {
	if label != "" {
		return label
	}
	engine := row["engine"]
	if engine == "" {
		engine = "shell"
	}
	return engine + " · " + filepath.Base(row["folder"])
}

// Called only for a row that passed the access rule. An included session keeps the watcher's
// sample, as it did before access was chosen per session. The watcher picks its tool summary by
// directory, so that line is sent only when it was read from this conversation's own file.
func remoteSessionActivity(row map[string]string, watched map[string]memberActivity) {
	a, ok := watched[row["key"]]
	if ok && row["key"] != "" && row["detected"] != "true" {
		if a.Owner != remoteRowID(row) {
			a.Doing = ""
		}
	} else {
		a = memberActivity{State: "idle"}
		if row["detected"] != "true" || remoteRequire(remoteConversationID("", row["key"]), "retained shell screen") == nil {
			a = remotePaneActivity(row["pane"], row["engine"]+":"+row["key"]+":"+row["window"]+":"+row["title"], time.Now())
		}
	}
	row["state"], row["glyph"], row["lastLine"] = a.State, remoteStateGlyph(a.State), a.Doing
}
