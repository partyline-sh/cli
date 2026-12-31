package main

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var remoteAccessID = regexp.MustCompile(`^[a-z][a-z0-9_-]*:[^\s:][^\s]*$`)

const remoteAccessUsage = "usage: ptln remote access [ls | on <session|chat|loops|jobs> | off <session|chat|loops|jobs>]"

// One sentence, printed whenever a shell is turned on for the phone.
const remoteShellWarning = "Warning: a shell on the phone can reach everything this computer account can, including every other session and this command, and every paired phone can use it.\n"

func validRemoteAccessID(id string) bool {
	return utf8.ValidString(id) && len(id) <= 4096 && strings.IndexFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0 && (id == "chat" || id == "loops" || id == "jobs" || remoteAccessID.MatchString(id) && !strings.HasPrefix(id, "pane:"))
}

// remoteShellGrant: the id gives the phone a shell, or the right to make one.
func remoteShellGrant(id string) bool {
	return strings.HasPrefix(id, "terminal:") || strings.HasPrefix(id, "phone:")
}

func remoteAccess(args []string, out io.Writer) error {
	if len(args) == 0 {
		args = []string{"ls"}
	}
	if args[0] == "ls" && len(args) == 1 {
		return remoteAccessList(out)
	}
	if len(args) != 2 || (args[0] != "on" && args[0] != "off") {
		return errors.New(remoteAccessUsage)
	}
	on, id := args[0] == "on", args[1]
	if !validRemoteAccessID(id) {
		return errors.New("session must be a stable engine:<session-id>, chat, loops or jobs; inspect with ptln remote access")
	}
	if remoteCommandInPhonePane() {
		return errors.New("ptln remote access " + args[0] + " refused: this command is running inside a pane the phone can use, and phone access cannot be changed from there; run it from a pane that is not included; inspect with ptln remote access")
	}
	note := ""
	if pane := strings.TrimPrefix(id, "terminal:"); pane != id && remoteSessionPane.MatchString(pane) {
		stable, err := remoteTerminalForPane(pane, on)
		if err != nil {
			return err
		}
		id, note = stable, "Pane "+pane+" is "+stable+".\n"
	}
	if on {
		if err := remoteMayInclude(id); err != nil {
			return remoteLocalError(err) // a data boundary: the person is told which
		}
		if strings.HasPrefix(id, "terminal:") && id != "terminal:new" {
			if panes, err := remoteAccessPanes(); err == nil {
				for _, p := range panes {
					if key, _, _ := remotePaneLocalMetadata(p.pane); key == id && p.ownScreen() {
						return errors.New("pane " + p.pane + " shows one of Partyline's own screens and cannot be included as a terminal; use the chat or loops switch (ptln remote access on chat)")
					}
				}
			}
		}
		if !remoteShellGrant(id) && strings.Contains(id, ":") {
			note += remoteAdoptLegacy(id)
		}
	}
	if on && (id == "chat" || strings.HasPrefix(id, "claude:") || strings.HasPrefix(id, "codex:")) {
		if err := remoteAccessTurnedOn(id, time.Now()); err != nil {
			return err
		}
	}
	live := remoteLiveTerminalIDs()
	if err := updateRemoteLists(func(included, excluded []string) ([]string, []string) {
		included = remotePruneShellGrants(included, live)
		if on {
			included = withID(included, id)
		} else {
			included = withoutID(included, id)
		}
		return included, excluded // the mailbox collector reads remote_included; the old list is left as it is
	}); err != nil {
		return err
	}
	fmt.Fprintf(out, "%sPhone access %s for %s.\n", note, args[0], id)
	if !on {
		if err := remoteReportRevoked(out); err != nil {
			return err
		}
	}
	if on && remoteShellGrant(id) {
		fmt.Fprint(out, remoteShellWarning)
	}
	return nil
}

// remoteLiveTerminalIDs is the shell ids recorded on panes that exist now; ok is false when tmux
// could not be asked, and then nothing is pruned.
func remoteLiveTerminalIDs() map[string]bool {
	panes, err := remoteAccessPanes()
	if err != nil {
		return nil
	}
	live := map[string]bool{}
	for _, p := range panes {
		if key, _, _ := remotePaneLocalMetadata(p.pane); strings.HasPrefix(key, "terminal:") {
			live[key] = true
		}
	}
	return live
}

// A shell's grant ends with its shell: an id whose pane is gone can never match a pane again.
func remotePruneShellGrants(included []string, live map[string]bool) []string {
	if live == nil {
		return included
	}
	kept := []string{}
	for _, id := range included {
		if !strings.HasPrefix(id, "terminal:") || id == "terminal:new" || live[id] {
			kept = append(kept, id)
		}
	}
	return kept
}
