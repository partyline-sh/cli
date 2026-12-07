package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"partyline.sh/partyline/internal/mailbox"
)

// A session can be turned on for the phone, and its text queued for it, before its repository
// becomes a boundary. So membership is asked again wherever something would reach a phone:
//
//	every pane read and write   remoteRowAccess: the session list, the screen, its history, the
//	                            live screen, the transcript, input, uploads, resize, close
//	saved conversations         the session manager's list and open (remoteSavedBoundary)
//	transcripts                 the conversation's own recorded folder (remoteTranscriptOutside)
//	loops, jobs, contractors    each record's repository (remoteWithheld)
//	the mailbox                 each delivery's origin, when collected and again when sealed
//	                            (remoteDeliveryIncluded); declaring a boundary removes what is
//	                            queued and not yet sealed (boundary_cmd.go)
//	what a peer has queued      boundaryStamp is part of the policy the channel compares before
//	                            every transmission, so a declaration re-decides open streams
//
// The decision comes after the access rule: a session that is not included is told that, and
// only an included one can learn it is in a boundary.

// remoteRowBoundary refuses a pane that is, or was started, in a boundary.
func remoteRowBoundary(row map[string]string) error {
	return remoteBoundaryRefusal("session "+row["pane"], remoteRowID(row), remoteRowDirs(row)...)
}

// remoteSavedBoundary refuses a saved conversation whose recorded folder is in a boundary.
func remoteSavedBoundary(action string, s aiSession) error {
	return remoteBoundaryRefusal(action, remoteConversationID(s.Tool, s.ID), s.Cwd, s.resumeDir)
}

// remoteTranscriptOutside is s, or nil when the conversation's own folder is in a boundary: its
// transcript is then not read for the phone, wherever the pane showing it is now.
func remoteTranscriptOutside(s *aiSession) *aiSession {
	if s == nil || remoteSavedBoundary("transcript", *s) != nil {
		return nil
	}
	return s
}

// remoteWithheld answers, for one snapshot, whether records of a repository are left out of what
// the phone gets. It asks once for each folder. A record with no folder is left out while any
// boundary is declared.
type remoteWithheld map[string]bool

func (w remoteWithheld) repo(dir string) bool {
	out, asked := w[dir]
	if !asked {
		out = remoteBoundaryRefusal("record", "", dir) != nil
		w[dir] = out
	}
	return out
}

// run is repo for a loop's run, by its id; a planned step is asked through its batch's first run.
func (w remoteWithheld) run(id, batch string) bool {
	if id == "" || !loopIDPattern.MatchString(id) {
		id = ""
		if b, err := loadBatch(batch); err == nil && len(b.Runs) > 0 {
			id = b.Runs[0]
		}
	}
	r, err := loadLoopRun(id)
	if err != nil {
		return w.repo("")
	}
	return w.repo(r.Repo)
}

// remoteOriginPerson is the origin of what the person wrote: it is theirs wherever they sit.
const remoteOriginPerson = "@person"

// remoteDeliveryIncluded is the mailbox's decision for one delivery, read as things are now: its
// conversation is on the list, and the folder its text came from (origin) is outside every
// boundary. An unreadable list or a boundary that cannot be answered is an error, not a refusal:
// nothing is sealed and nothing is removed until it can be answered.
func remoteDeliveryIncluded(conversation, origin string) (bool, error) {
	s, err := loadSettings()
	if err != nil {
		return false, err
	}
	if !slices.Contains(s.RemoteIncluded, conversation) {
		return false, nil
	}
	return remoteOriginOutside(origin)
}

// remoteOriginOutside: text from origin may leave for the phone. An origin that is not known is
// withheld while any boundary is declared.
func remoteOriginOutside(origin string) (bool, error) {
	switch origin {
	case remoteOriginPerson:
		return true, nil
	case "":
		return !boundariesDeclared(), nil
	}
	b, err := boundaryForCached(origin)
	return b == nil && err == nil, err
}

// boundaryStamp changes whenever what is declared changes: the two files, as they are.
func boundaryStamp() string {
	file, _ := os.ReadFile(boundariesPath())
	list, _ := os.ReadFile(boundariesListPath())
	return string(file) + "\x00" + string(list)
}

// boundaryRevokeQueued is what declaring a boundary does to the phone's mailbox: what is queued
// from it and not yet sealed is removed, through the one removal (remoteRevokeQueued). It says
// what was removed and why, and when the mailbox cannot be decided now, what happens instead.
func boundaryRevokeQueued(out io.Writer) {
	r, err := remoteRevokeQueued()
	boundaryReportRevoked(out, r, err)
}

func boundaryReportRevoked(out io.Writer, r mailbox.Revoked, err error) {
	if err != nil {
		fmt.Fprintf(out, "Phone mailbox: nothing queued was removed now, because it could not be checked (%v). Nothing is sealed for sending until it is decided again; a delivery whose origin stays unanswerable for %d minutes is removed, not sent.\n", err, int(mailbox.UnansweredFor.Minutes()))
		return
	}
	if r.Removed == 0 && r.InFlight == 0 {
		return
	}
	fmt.Fprintf(out, "Phone mailbox: %d queued %s removed for good", r.Removed, plural(r.Removed, "message", "messages"))
	if why := boundaryRemovedWhy(r); why != "" {
		fmt.Fprintf(out, " (%s)", why)
	}
	fmt.Fprintf(out, ". %d already sealed for sending (in flight) will still arrive.\n", r.InFlight)
}

// boundaryRemovedWhy is why the removed deliveries were removed, by cause.
func boundaryRemovedWhy(r mailbox.Revoked) string {
	other := r.Removed - r.NoOrigin - r.Unanswered
	var why []string
	if r.NoOrigin > 0 {
		why = append(why, fmt.Sprintf("%d queued by an older version of partyline, which did not record the folder its text came from: every such message, in any conversation, is removed once a boundary exists", r.NoOrigin))
	}
	if r.Unanswered > 0 {
		why = append(why, fmt.Sprintf("%d whose origin could not be answered for %d minutes", r.Unanswered, int(mailbox.UnansweredFor.Minutes())))
	}
	if other > 0 {
		why = append(why, fmt.Sprintf("%d from inside a boundary, or from a conversation not turned on for the phone", other))
	}
	return strings.Join(why, "; ")
}
