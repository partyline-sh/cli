package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// accessPane is one pane of the Partyline session as the access command sees it: read-only.
// key and spec come from format lookup, so they may be inherited from the window.
type accessPane struct {
	pane, window, tab, command, key, spec string
	panes                                 int // panes in its window
}

func remoteAccessPanes() ([]accessPane, error) {
	out, err := tmuxCmd("list-panes", "-s", "-t", "="+tmuxSessionName+":", "-F", "#{pane_id}\t#{window_id}\t#{window_index}\t#{window_panes}\t#{pane_current_command}\t#{@ptln_key}\t#{@ptln_spec}").Output()
	if err != nil {
		return nil, err
	}
	var panes []accessPane
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 7 {
			n, _ := strconv.Atoi(f[3])
			panes = append(panes, accessPane{pane: f[0], window: f[1], tab: f[2], panes: n, command: f[4], key: f[5], spec: f[6]})
		}
	}
	return panes, nil
}

// ownScreen: the pane is running Partyline itself (the chat room, the loops board, a menu).
func (p accessPane) ownScreen() bool {
	return p.command == "ptln" || p.command == "partyline" || p.command == filepath.Base(selfExe())
}

// legacy: this pane's identity exists only on its window, written by an older Partyline, and
// names the conversation id. Such a pane has no record of its own, so the phone is refused it.
func (p accessPane) legacy(id string) bool {
	key, spec, _ := remotePaneLocalMetadata(p.pane)
	sp, ok := decodePaneSpec(p.spec)
	if key != "" || spec != "" || !ok || remoteConversationID(sp.Engine, p.key) != id {
		return false
	}
	out, err := tmuxCmd("show-options", "-w", "-v", "-t", p.window, "@ptln_key").Output()
	return err == nil && strings.TrimSpace(string(out)) == p.key
}

// remoteAdoptLegacy writes the pane-level record for a conversation an older Partyline tagged
// on its window, when that window holds exactly one pane: then the window's tags can only mean
// that pane. With more panes nothing is written and the note says what the person must do.
func remoteAdoptLegacy(id string) (note string) {
	panes, _ := remoteAccessPanes()
	for _, p := range panes {
		if !p.legacy(id) {
			continue
		}
		if p.panes != 1 {
			return "Not usable from the phone yet: " + id + " is open in tab " + p.tab + ", which an older Partyline tagged and which now holds more than one pane. Close and reopen the session.\n"
		}
		if tmuxCmd("set-option", "-p", "-t", p.pane, "@ptln_key", p.key).Run() == nil && tmuxCmd("set-option", "-p", "-t", p.pane, "@ptln_spec", p.spec).Run() == nil {
			return "Recorded pane " + p.pane + " as " + id + " (an older Partyline had tagged only its tab).\n"
		}
	}
	return ""
}

// remoteTerminalForPane turns `terminal:%N` into that pane's stable shell id. Turning it on tags
// the pane, once; listing never does.
func remoteTerminalForPane(pane string, tag bool) (string, error) {
	panes, err := remoteAccessPanes()
	if err != nil {
		return "", errors.New("no Partyline session is running; inspect with ptln remote access")
	}
	for _, p := range panes {
		if p.pane != pane {
			continue
		}
		if p.ownScreen() {
			return "", errors.New("pane " + pane + " shows one of Partyline's own screens and cannot be included as a terminal; use the chat or loops switch (ptln remote access on chat)")
		}
		key, spec, _ := remotePaneLocalMetadata(pane)
		if sp, ok := decodePaneSpec(spec); ok && !declaredShell(sp.Engine) {
			return "", errors.New("pane " + pane + " is a conversation, not a shell; turn it on by its id (ptln remote access ls)")
		}
		if strings.HasPrefix(key, "terminal:") {
			return key, nil
		}
		if key != "" || !tag {
			return "", errors.New("pane " + pane + " has no shell id; inspect with ptln remote access")
		}
		return remoteLocalTerminalID(pane)
	}
	return "", errors.New("pane " + pane + " is not in the Partyline session; inspect with ptln remote access")
}

// remoteCommandInPhonePane reports whether this process runs inside a pane the phone can use: an
// included pane of the Partyline session, or any phone terminal. A phone-driven shell or agent
// must not widen access through the command. A variable so tests can stand in for tmux and ps.
var remoteCommandInPhonePane = func() bool {
	chain := append([]int{os.Getpid()}, processAncestors(os.Getpid())...)
	if out, err := exec.Command("tmux", "-L", phoneTerminalRegistry().Socket, "list-panes", "-a", "-F", "#{pane_pid}").Output(); err == nil {
		for _, pid := range strings.Fields(string(out)) {
			for _, own := range chain {
				if strconv.Itoa(own) == pid {
					return true
				}
			}
		}
	}
	pane := chatAncestorPane()
	return pane != "" && remotePaneAccess(pane) == nil
}
