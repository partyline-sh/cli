package main

import "strings"

// tmuxCaptureScreens is the visible screen of each pane, read in one tmux command: the panes'
// capture-pane commands chained with ";", a marker line printed before each. One process however
// many panes there are, where a capture each cost a process per pane on every status read. A pane
// that could not be read (gone since it was listed) is missing from the map: when the chain fails
// or its output does not split into one screen per pane, each pane is read on its own instead.
func tmuxCaptureScreens(panes []string) map[string]string {
	out := map[string]string{}
	if len(panes) == 0 {
		return out
	}
	var args []string
	for i, p := range panes {
		if i > 0 {
			args = append(args, ";")
		}
		args = append(args, "display-message", "-p", tmuxCaptureMark, ";", "capture-pane", "-p", "-t", p)
	}
	if b, err := tmuxCmd(args...).Output(); err == nil {
		parts := strings.Split(string(b), tmuxCaptureMark+"\n")
		if len(parts) == len(panes)+1 && parts[0] == "" {
			for i, p := range panes {
				out[p] = parts[i+1]
			}
			return out
		}
	}
	for _, p := range panes {
		if b, err := tmuxCmd("capture-pane", "-p", "-t", p).Output(); err == nil {
			out[p] = string(b)
		}
	}
	return out
}

// tmuxCaptureMark separates the screens: no tmux format or strftime sequence is in it, and it does
// not start with a dash, which display-message would take for a flag.
const tmuxCaptureMark = "ptln-screen-a7c4e1"
