package main

import (
	"errors"
	"slices"
	"strings"
)

// The phone and a data boundary. Nothing of a session that works in a boundary goes to a phone:
// it cannot be turned on for the phone (remoteMayInclude), and because a session can be turned
// on before its repository becomes a boundary, every read and every delivery asks again
// (boundary_phone_read.go). remoteBoundaryRefusal is the one question all of them ask.
//
// A refusal sent to the phone names the rule only. The folder and the boundary are in the detail,
// which is written to the computer's log (remote_refusal.go).

const (
	remoteRuleBoundary        = "this session is in a data boundary"
	remoteRuleBoundaryUnknown = "whether this session is in a data boundary could not be read"
	remoteBoundaryInspect     = "; inspect with ptln boundary ls"
)

// remoteBoundaryRefusal refuses action when one of dirs is in a boundary, or when that cannot be
// answered: an unreadable boundaries file, a marker with no policy, git that cannot be asked, or
// no folder to ask about while boundaries are declared. nil means every folder is outside.
// subject (a conversation id) is for the computer's log only; the phone is sent action and rule.
func remoteBoundaryRefusal(action, subject string, dirs ...string) error {
	local := action
	if subject != "" {
		local += " for " + subject
	}
	asked := false
	for i, dir := range dirs {
		if dir == "" || slices.Contains(dirs[:i], dir) {
			continue
		}
		asked = true
		b, err := boundaryForCached(dir)
		if err != nil {
			return remoteRefusal{phone: action + " refused: " + remoteRuleBoundaryUnknown + remoteBoundaryInspect, detail: local + ": " + err.Error()}
		}
		if b != nil {
			return remoteRefusal{phone: action + " refused: " + remoteRuleBoundary + remoteBoundaryInspect,
				detail: local + ": " + dir + " is in the boundary " + b.Path + ", and the phone is off inside a boundary. `ptln boundary check " + dir + "` shows the boundary"}
		}
	}
	if !asked && boundariesDeclared() {
		return remoteRefusal{phone: action + " refused: " + remoteRuleBoundaryUnknown + remoteBoundaryInspect,
			detail: local + ": the folder it works in is not recorded, so whether it is in a boundary is unknown. `ptln boundary ls` lists the boundaries"}
	}
	return nil
}

// remoteLocalError is err as the person at the computer is told it: the detail, with the folder
// and the boundary, where a phone would get the rule alone.
func remoteLocalError(err error) error {
	var r remoteRefusal
	if errors.As(err, &r) && r.detail != "" {
		return errors.New(r.detail)
	}
	return err
}

// remoteMayInclude refuses to turn a session on for the phone when it works in a boundary. The
// switches (chat, loops, jobs, creating a shell) are not sessions: what they send is filtered
// record by record. A phone's own terminal is a shell on the whole account and starts in the
// home folder; it is decided like any shell the person turns on, by where it is.
func remoteMayInclude(session string) error {
	switch session {
	case "chat", "loops", "jobs", "terminal:new", "phone:new":
		return nil
	}
	if strings.HasPrefix(session, "phone:") {
		return nil // not in Partyline's own tmux: there is no pane record to ask about
	}
	return remoteBoundaryRefusal("phone access", session, remoteSessionDirs(session)...)
}

// remoteSessionDirs is every folder this computer records the session id as working in: the
// panes it is open in now (where the pane is, and where it was started), and the saved
// conversation's own folder. None means nothing is recorded.
func remoteSessionDirs(id string) []string {
	var dirs []string
	for _, row := range remoteSessionInventory() {
		if remoteRowID(row) == id || remoteConversationID("", row["key"]) == id {
			dirs = append(dirs, remoteRowDirs(row)...)
		}
	}
	all, _, _ := loadLauncherSnapshot()
	for _, s := range all {
		if remoteConversationID(s.Tool, s.ID) == id {
			dirs = append(dirs, s.Cwd, s.resumeDir)
		}
	}
	return dirs
}

// remoteRowDirs is where a pane is now and where Partyline started it.
func remoteRowDirs(row map[string]string) []string {
	return []string{row["folder"], row["started"]}
}
