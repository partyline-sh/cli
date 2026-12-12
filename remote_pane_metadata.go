package main

import "strings"

// show-options without -A reads only pane-local options, unlike format lookup. now is the
// conversation the engine's own prompt hook last reported in this pane, when it is not the
// recorded one (remote_pane_confirm.go).
func remotePaneLocalMetadata(pane string) (key, spec, now string) {
	out, err := tmuxCmd("show-options", "-p", "-t", pane).Output()
	if err != nil {
		return "", "", ""
	}
	terminal := ""
	for _, line := range strings.Split(string(out), "\n") {
		name, value, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		value = strings.Trim(value, "\"")
		switch name {
		case "@ptln_key":
			key = value
		case "@ptln_terminal_id":
			terminal = value
		case "@ptln_spec":
			spec = value
		case remotePaneNowOption:
			now = value
		}
	}
	if key == "" {
		key = terminal
	}
	return key, spec, now
}
