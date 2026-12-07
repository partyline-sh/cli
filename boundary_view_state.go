package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What `ptln boundary check` adds to a boundary's own lines: the state of each thing partyline
// turns off inside it, the reminder about the engines' own sharing, and the sessions running in
// it with the model each is on.

// boundaryOffList is what partyline does not do inside a boundary, a sentence each. None of it
// is a setting: the way to have one of them back is to edit or remove the boundary.
const boundaryOffList = "Inside this boundary partyline does not do the following, and no setting turns any of it back on:\n" +
	"  Memory: nothing is captured from a session, no overview is written, memory is neither offered to a session nor refreshed in it, and the map is not written into AGENTS.md.\n" +
	"  Chat: a session here cannot be added to the room, cannot send to it and is handed nothing from it; what it posted earlier is kept from the phone and from other sessions.\n" +
	"  Disputes: the outside dispute service is not asked about a finding in this repository.\n" +
	"  Slack: a job's result is not posted.\n" +
	"  Phone: no session, loop or job here is sent to a phone, and what was queued for the mailbox is removed.\n" +
	"  Loops and jobs: neither starts here in this version.\n" +
	"  Sharing: a command that asks for it (`opencode --share`) is not started. Partyline does not read an engine's own configuration: turn session sharing off there yourself.\n"

// boundarySessionsList is the open sessions in b, each with the model its engine's store records.
func boundarySessionsList(b *boundary) string {
	var lines []string
	for _, it := range boundaryOpenSessions() {
		if it.bound.path != b.Path {
			continue
		}
		model := "model not known"
		switch {
		case it.bound.outside:
			model = menuOutsideBoundary + ": on " + it.bound.model
		case it.bound.model != "":
			model = "on " + it.bound.model
		}
		lines = append(lines, fmt.Sprintf("  tab %s  %s  %s  %s", it.num, it.engine, strings.TrimSpace(it.label), model))
	}
	if len(lines) == 0 {
		return "Sessions running in it: none.\n"
	}
	return "Sessions running in it (the model is the one the engine's own store records; \"not known\" where it records none or cannot be read):\n" + strings.Join(lines, "\n") + "\n"
}

// A session started in a folder that CONTAINS a boundary is not in it: nothing restricts its
// engine or model, and it works above the boundary's files. The person is warned once a day for
// each such folder (recorded on disk, so every ptln process counts as one), and the session
// starts. `ptln boundary check` says it every time.

func boundaryWarnedPath() string { return filepath.Join(stateDir(), "boundary-warned.json") }

// reportBoundaryContains is where the warning goes; a variable so a test can read it.
var reportBoundaryContains = func(text string) {
	fmt.Fprintln(os.Stderr, "ptln:", text)
	postNotice(text)
	showNotices(false)
}

// boundariesBeneath is the declared boundaries that lie inside dir.
func boundariesBeneath(dir string) []string {
	at := resolveDir(dir)
	var inside []string
	for _, b := range loadBoundaries().list {
		if pathUnder(resolveDir(b.Path), at) {
			inside = append(inside, b.Path)
		}
	}
	return inside
}

// boundaryContainsText is the sentence about a folder with boundaries beneath it, "" with none.
func boundaryContainsText(dir string) string {
	inside := boundariesBeneath(dir)
	if len(inside) == 0 {
		return ""
	}
	return dir + " contains the boundary " + strings.Join(inside, " and the boundary ") +
		". A session started here is not inside that boundary: no boundary restricts its engine or model, and it works above those files. Start it inside the boundary to work under it; `ptln boundary ls` lists the boundaries."
}

func boundaryWarnContains(what, dir string) {
	text := boundaryContainsText(dir)
	if text == "" {
		return
	}
	today, key := time.Now().Format("2006-01-02"), resolveDir(dir)
	_ = withBoundaryLock(func() error {
		told := map[string]string{}
		if b, err := os.ReadFile(boundaryWarnedPath()); err == nil {
			_ = json.Unmarshal(b, &told)
		}
		if told[key] == today {
			return nil
		}
		for folder, day := range told { // a day's record is all that is kept
			if day != today {
				delete(told, folder)
			}
		}
		told[key] = today
		if b, err := json.Marshal(told); err != nil || relayPrivateFile(boundaryWarnedPath(), b) != nil {
			return nil // not recorded: say nothing rather than the same thing on every start
		}
		reportBoundaryContains("warning: " + what + " starts in a folder that contains a boundary. " + text)
		return nil
	})
}
