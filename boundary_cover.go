package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	eng "partyline.sh/partyline/internal/engine"
)

// Which running sessions the read block covers. The block is given at launch, so a session that
// was already running when a boundary was declared, or when a new worktree or copy of one
// appeared, keeps the access it had until it is restarted. The guarantee is for sessions started
// or restarted after the boundary and its copies existed; this file says which those are.

// runningSession is one session in a partyline pane, with what it was blocked from when started.
type runningSession struct {
	pane, key, cover, startDir string
	spec                       Spec
}

// runningSessions lists them. A variable so a test can stand in for tmux.
var runningSessions = tmuxRunningSessions

func tmuxRunningSessions() []runningSession {
	out, err := tmuxCmd("list-panes", "-s", "-t", tmuxSessionName, "-F", "#{pane_id}\t#{@ptln_key}\t#{@ptln_block}\t#{pane_start_path}\t#{@ptln_spec}").Output()
	if err != nil {
		return nil
	}
	var list []runningSession
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.SplitN(line, "\t", 5)
		if len(f) != 5 {
			continue
		}
		if sp, ok := decodePaneSpec(f[4]); ok && !isFixtureKey(f[1]) {
			list = append(list, runningSession{pane: f[0], key: f[1], cover: f[2], startDir: f[3], spec: sp})
		}
	}
	return list
}

// coverage is s's state: "covered", "restart needed" or an engine's "not blocked" line, with
// what the state rests on. shown false: s is a shell, which starts no model.
func (s runningSession) coverage() (state, detail string, shown bool) {
	if plainShell(s.spec.Argv) {
		return "", "", false
	}
	ask := s.spec
	if ask.Dir == "" {
		ask.Dir = s.startDir
	}
	now, err := sessionProtectedPaths(ask)
	if err != nil {
		return "restart needed", "what is kept from it cannot be worked out: " + err.Error(), true
	}
	program := filepath.Base(s.spec.Argv[0])
	name := program
	if e, known := eng.ForProgram(program); known {
		name = e.Name
	}
	switch had, tagged := decodeCover(s.cover); {
	case len(now) == 0:
		return "covered", "it is outside no boundary", true
	case !slices.Contains(blockedEngines, name):
		return unblockedReason, "", true
	case !tagged:
		return "restart needed", "it was started before a boundary was declared, or by a partyline that set no read block", true
	default:
		index, indexOpen := resolveDir(searchDir()), false
		for _, p := range now {
			switch {
			case withinAny(p, had):
			case p == index:
				indexOpen = true // not a boundary's files: said apart, after every boundary's path
			default:
				return "restart needed", p + " appeared after it was started", true
			}
		}
		if indexOpen {
			return "restart needed", coverIndexOnly, true
		}
	}
	return "covered", "", true
}

// coverIndexOnly is the detail of a session that is kept from every boundary's files and was
// started before the conversation search index was one of the paths kept from it (a session
// started by an older partyline). It reads no boundary.
const coverIndexOnly = "it is kept from every boundary's files, and can read the conversation search index until restarted"

func (s runningSession) name() string {
	if s.key == "" {
		return specName(s.spec)
	}
	return specName(s.spec) + " (" + s.key + ")"
}

// restartAdvice is how a session that needs a restart is restarted.
const restartAdvice = "close it and open it again from the picker (ctrl-\\), or resume it in a terminal with `ptln llms resume <id>`"

// uncoveredHead heads uncoveredSessions' list; the ctrl-\ menu finds the list by it (uncoveredIn).
const uncoveredHead = "Running sessions the boundaries are not kept from (the read block is set when a session starts)"

// uncoveredSessions writes every running session that is not covered, with the way to restart
// it. `ptln boundary add` and `edit` end with it. It reports how many it listed.
func uncoveredSessions(out io.Writer) int {
	var lines []string
	for _, s := range runningSessions() {
		if state, detail, shown := s.coverage(); shown && state != "covered" {
			lines = append(lines, "  "+s.name()+"  "+joinDetail(state, detail))
		}
	}
	for _, line := range otherRunning() { // boundary_cover_more.go
		if strings.Contains(line, "restart needed") {
			lines = append(lines, "  "+line)
		}
	}
	if len(lines) > 0 {
		fmt.Fprintf(out, "%s:\n%s\nTo restart one: %s.\n", uncoveredHead, strings.Join(lines, "\n"), restartAdvice)
	}
	return len(lines)
}

func joinDetail(state, detail string) string {
	if detail == "" {
		return state
	}
	return state + ": " + detail
}

// coverNotice is the watcher's part: one notice when running sessions stop being covered (a new
// worktree or copy of a boundary appeared). It asks at most once a minute, and says nothing
// again until what is uncovered changes.
func coverNotice() func() {
	var asked time.Time
	said := ""
	return func() {
		if time.Since(asked) < time.Minute || !boundariesDeclared() {
			return
		}
		asked = time.Now()
		var need, index []string
		for _, s := range runningSessions() {
			switch state, detail, shown := s.coverage(); {
			case !shown || state != "restart needed":
			case detail == coverIndexOnly:
				index = append(index, s.name())
			default:
				need = append(need, s.name()+": "+detail)
			}
		}
		text := strings.Join(need, "; ")
		if text != "" {
			text = "These running sessions can read a data boundary until they are restarted: " + text + ". "
		}
		if len(index) > 0 {
			text += "These running sessions can read the conversation search index until restarted (no boundary's files): " + strings.Join(index, "; ") + ". "
		}
		if text != "" && text != said {
			postNotice(text + "To restart one: " + restartAdvice + ". `ptln boundary check` shows each session")
		}
		said = text
	}
}

// readBlockNotCovered is what the read block does not cover, in these words wherever coverage is
// reported.
const readBlockNotCovered = "Not covered: tools provided by MCP servers (an MCP server is its own process outside the engine's sandbox), sessions not started by Partyline, and sessions already running. " +
	"A permission mode changed inside a running session is not covered either.\n"
