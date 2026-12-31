package main

import (
	"fmt"
	"io"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// readBlockHandCopies is the limit of that list, wherever it is shown.
const readBlockHandCopies = "A copy of a boundary's files made by hand (cp, rsync, a clone) is not known in advance and is not in that list; one that carries the marker is added once partyline has been asked about that folder (a session started in it, a message sent from it).\n"

// readBlockReport is the part of `ptln boundary check` about reading from OUTSIDE a boundary:
// per engine whether partyline blocks it, what is not covered, and each running session.
// dir is the folder asked about, whose project settings claude would merge.
func readBlockReport(out io.Writer, dir string) {
	if !boundariesDeclared() {
		return
	}
	fmt.Fprint(out, "\nReading a boundary's files from outside it, for sessions partyline starts while a boundary exists:\n")
	for _, name := range eng.Names() {
		state := unblockedReason
		switch name {
		case "claude":
			state = "blocked: interactive sessions, headless runs and the loop builder, in the permission modes " + strings.Join(claudeBlockModes, " and ") +
				" (a session that would start in another mode is not started). Reviewers, the arbiter and the other restricted runs take no settings: Claude's restricted mode confines their file tools to their own folder (relied on, not measured here), and one is not started in a folder that has a boundary below it. Not started outside a boundary on Linux, where this was not measured"
		case "codex":
			state = "blocked: interactive sessions, the loop builder, reviewers and the arbiter. Jobs: refused while a boundary exists. " +
				"A command with a sandbox flag, a profile, a feature switch, --add-dir, or an image inside a boundary is not started, nor is one whose config.toml turns the sandbox off or has permissions of its own; nor is codex outside a boundary on Linux, where this was not measured"
		}
		fmt.Fprintf(out, "  %-12s %s\n", name, state)
	}
	fmt.Fprint(out, readBlockNotCovered+
		"Codex sessions started while a boundary exists run under Partyline's permission profile instead of your sandbox setting. "+
		"The profile does not open partyline's chat folder (--add-dir beside a profile was not measured), so `ptln chat` does not work from inside such a session.\n"+
		"Sessions outside a boundary now run with Claude's sandbox on. If a command fails in a session, run it in an ordinary terminal: one that works there and fails in the session was refused by the sandbox.\n")
	paths, err := protectedPaths()
	if err != nil {
		fmt.Fprintf(out, "What is kept from them cannot be listed: %v\n", err)
	} else {
		fmt.Fprintf(out, "Kept from them (a session inside a boundary keeps its own):\n  %s\n%s", strings.Join(paths, "\n  "), readBlockHandCopies)
		if warn := claudeSettingsWarnings(dir, paths); len(warn) > 0 {
			fmt.Fprintf(out, "Your own claude settings files are not rewritten, and these can weaken the block for a claude started in %s:\n  %s\n", dir, strings.Join(warn, "\n  "))
		}
	}
	var lines []string
	for _, s := range runningSessions() {
		if state, detail, shown := s.coverage(); shown {
			lines = append(lines, "  "+s.name()+"  "+joinDetail(state, detail))
		}
	}
	for _, line := range otherRunning() { // contractors, jobs, sessions outside the panes
		lines = append(lines, "  "+line)
	}
	if len(lines) > 0 {
		fmt.Fprintf(out, "Running sessions:\n%s\nTo restart one: %s.\n", strings.Join(lines, "\n"), restartAdvice)
	}
	fmt.Fprint(out, readBlockNoRecord)
}
