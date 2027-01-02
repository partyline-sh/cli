package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"partyline.sh/partyline/internal/clispec"
)

const loopGuidePointer = "To run work through a partyline loop (planned, checked and reviewed), run `ptln loop " + clispec.LoopGuide + "`. " + loopModeGuidance

// Keep this separate from memory's seen timestamp: the pointer must reach sessions
// with no memory, including sessions with memory refresh disabled.
func loopGuidePointerForSession(sessionID string) string {
	key := "session:" + sessionID
	if sessionID == "" {
		key = chatSelfPaneKey()
		if key == "" {
			return ""
		}
	}
	path := filepath.Join(stateDir(), "loop-guide-seen", fmt.Sprintf("%x", sha256.Sum256([]byte(key))))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return ""
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ""
	}
	_ = f.Close()
	return loopGuidePointer + "\n"
}

func renderLoopGuide(engine string) string {
	cmd := func(name string) string { return "ptln loop " + name }
	var b strings.Builder
	b.WriteString("Partyline loop workflow\n\nUse a single run for one unit of work you will build in this session. Use a batch for two or more ordered steps, each with its own brief.\n\n")
	b.WriteString("Start it from inside the git repository the work is in (a worktree of it counts). A folder that only holds several repositories is not one: change into the repository first. One loop runs per repository at a time; loops in different repositories run side by side.\n\n")
	fmt.Fprintf(&b, "Write a Markdown brief with these required sections: %s. Acceptance must contain one run: <command> (exit 0) or file: <path> (must exist) per line. Brief template:\n\n%s\n", strings.Join(loopBriefSections, ", "), loopBriefTemplate)
	fmt.Fprintf(&b, "Single run: `%s --brief <file> --checks \"<cmd>\"`\nBatch: `%s --brief <step1> --brief <step2> --checks \"<cmd>\"`\nRepeat --checks for multiple checks.\n\n", cmd(clispec.LoopStart), cmd(clispec.LoopBatch)+" "+clispec.LoopStart)
	b.WriteString(loopGuideCheckPlacement)
	b.WriteString(loopModeGuidance + " A wording change to an existing label can be Quick. A permission change in a frontend form requires Strict. Set `mode` in the approved config. Include checks that fail if required rendering is skipped.\n\n")
	b.WriteString("For required browser verification, put `browser: required` under Verification. The acceptance `run:` command must print `PTLN_BROWSER_VERIFIED` after the required browser tests actually pass. List each required screenshot as a `file:` entry.\n\n")
	b.WriteString("Partyline's reviewers read batch plans first. Unresolved plan blockers and disputes need a person. Otherwise the loop approves the brief by default. With Decisions set to \"ask me\" in the loop settings, the person approves in the approval popup (ctrl-\\ then a). Either way the session must never approve or operate that popup. Wait for approval and baseline checks to finish; build only when the loop tells you to start.\n\nFor a batch, contractors build each step, run checks and submit to review. The session only hears about failures; do not build the steps yourself. Partyline commits batch steps that pass and never pushes.\n\n")
	b.WriteString("Reviews converge. The first review finds the blockers; later reviews check the fixes, and only the changes since the last review can add a new blocker (or a quoted sentence of the brief it breaks). A blocker one reviewer raises counts only if another agrees, and each reviewer keeps at most 3. A batch's briefs are read at most twice. After 3 code reviews, a blocker still open goes to the person to decide, or to the batch review for a batch step.\n\n")
	fmt.Fprintf(&b, "For a single run, build the approved brief and run the checks. Write a report with these required sections: %s. Then run `%s <id> --report <file>`. Report template:\n\n%s\n", strings.Join(loopReportSections, ", "), cmd(clispec.LoopReady), loopReportTemplate)
	if engine == "codex" || engine == "gemini" {
		fmt.Fprintf(&b, "End your turn. When woken (or given the next prompt), read results with `%s <id>`.\n", cmd(clispec.LoopInbox))
	} else {
		fmt.Fprintf(&b, "Run `%s <id>` as a background task and end your turn; its output delivers results. Restart the listener after each delivery.\n", cmd(clispec.LoopListen))
	}
	fmt.Fprintf(&b, "Check each finding against the code. Fix findings and submit another report, or dispute a finding with `%s <id> <finding> --reason \"<evidence>\"`. The configured dispute process decides it; the session must never approve its own dispute.\n", cmd(clispec.LoopDispute))
	return b.String()
}

// loopGuideCheckPlacement tells the session where a batch's checks run before it chooses them, so
// a suite that needs local servers or a database is configured right the first time.
const loopGuideCheckPlacement = "Where checks run: a batch's checks run sandboxed with no network. On macOS that means a test cannot start a server on 127.0.0.1 or reach a local database; on Linux it gets a private loopback but still no host services. " +
	"Before starting, look at what the checks need. If tests start local servers (httptest, a pty), add `\"checks_container\": \"<pinned image, e.g. golang:1.27.3>\"` to the --config file: checks then run in that Linux image with their own loopback, the same on macOS and Linux (pull the image first). " +
	"If tests also need a service such as a test database, have the person create an internal network (`docker network create --internal <name>`), connect only that service to it, add `\"checks_network\": \"<name>\"`, and point the check at the service by its container name and port (e.g. host `<db-container>`, port 5432), not 127.0.0.1.\n\n"
