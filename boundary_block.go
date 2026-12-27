package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// The read block: what a session started OUTSIDE a data boundary is given so it cannot read the
// boundary's files. Each engine's own enforcement is used (an outer sandbox cannot be: a second
// one inside it fails), in exactly the form that was measured on that engine; a launch whose
// form was not measured is refused. withReadBlock is the one place a launch gets it.
//
// With no boundary declared nothing here reads git, changes an argv or refuses anything.

// readBlockOS is the system the engines run on. A variable so the macOS form and the Linux
// refusal are both tested wherever the tests run.
var readBlockOS = runtime.GOOS

// readBlockShow is the command a read-block refusal points at.
const readBlockShow = "`ptln boundary check` shows what is kept from sessions outside a boundary, and how"

// blockedEngines are the engines partyline can set a read block on.
var blockedEngines = []string{"claude", "codex"}

// withReadBlock returns argv, the command sp is about to be started with, carrying the read
// block for every boundary sp does not work in. cover records what was kept from it, for the
// pane it runs in (tagReadBlock); "" when no boundary is declared. An engine with no block is
// started as it is, with a warning once per session.
func withReadBlock(sp Spec, argv []string) (out []string, cover string, err error) {
	if len(argv) == 0 || plainShell(argv) || !boundariesDeclared() {
		return argv, "", nil
	}
	what := specName(sp)
	if sp.Run != "" {
		what = sp.Label
	}
	refuse := func(err error) ([]string, string, error) {
		return nil, "", &boundaryRefusal{what: what, rule: err.Error(), show: readBlockShow}
	}
	ask := sp
	ask.Argv = argv
	paths, err := sessionProtectedPaths(ask)
	if err != nil {
		return refuse(err)
	}
	cover = encodeCover(paths)
	if len(paths) == 0 {
		return argv, cover, nil
	}
	switch program := filepath.Base(argv[0]); program {
	case "claude":
		if out, err = claudeBlockArgv(readBlockOS, argv, paths); err != nil {
			return refuse(err)
		}
		return out, cover, nil
	case "codex":
		if out, err = codexSessionBlock(readBlockOS, sp.AccountHome, argv, paths); err != nil {
			return refuse(err)
		}
		return out, cover, nil
	default:
		warnUnblocked(sp, program)
		return argv, "", nil
	}
}

func encodeCover(paths []string) string {
	b, _ := json.Marshal(append([]string{}, paths...))
	return base64.StdEncoding.EncodeToString(b)
}

func decodeCover(cover string) (paths []string, ok bool) {
	b, err := base64.StdEncoding.DecodeString(cover)
	return paths, cover != "" && err == nil && json.Unmarshal(b, &paths) == nil
}

// tagReadBlock records on a pane what the session just started in it was blocked from, so
// `ptln boundary check` can say whether it still covers every boundary (boundary_cover.go). A
// relaunch with no record to make clears the one the pane carried: a session restarted while no
// boundary was declared has no block, and must not pass for covered when one is declared again.
func tagReadBlock(pane, cover string) {
	tagPane(pane, "@ptln_block", cover)
}

// tagMCPLimit records on a pane the MCP limit the session just started in it was given
// (mcpLimit.tag), "" for none, for the same check.
func tagMCPLimit(pane, tag string) { tagPane(pane, "@ptln_mcp", tag) }

func tagPane(pane, option, value string) {
	if value == "" {
		_ = tmuxCmd("set-option", "-p", "-u", "-t", pane, option).Run()
		return
	}
	_ = tmuxCmd("set-option", "-p", "-t", pane, option, value).Run()
}

// unblockedReason is what is said of an engine partyline sets no read block on.
const unblockedReason = "not blocked: this engine has no read block Partyline can set"

func warnedPath() string { return filepath.Join(stateDir(), "boundary-warned.json") }

// warnUnblocked says, once per session, that a session of an engine with no read block is
// starting while a boundary exists. The sessions already told are kept by key, like the held
// ones (boundary_held.go).
func warnUnblocked(sp Spec, program string) {
	name, reason := program, "partyline does not know this program and sets no read block on it"
	if e, known := eng.ForProgram(program); known {
		name, reason = e.Name, strings.TrimPrefix(unblockedReason, "not blocked: ")
	}
	var told []string
	if b, err := os.ReadFile(warnedPath()); err == nil {
		_ = json.Unmarshal(b, &told)
	}
	if sp.Key != "" {
		if slices.Contains(told, sp.Key) {
			return
		}
		if b, err := json.Marshal(append(told, sp.Key)); err == nil {
			_ = relayPrivateFile(warnedPath(), b)
		}
	}
	text := fmt.Sprintf("%s can read the files of your data boundaries: %s. `ptln boundary check` lists what is and is not blocked", name, reason)
	fmt.Fprintln(os.Stderr, "ptln: warning:", text)
	postNotice(text)
}

// restrictedRunBlocked refuses a restricted claude run (headlessClaude) that could read a
// boundary it is outside. Such a run ignores settings, so it cannot carry the read block; what
// keeps it from other files is that its file tools are confined to its working directory, which
// protects nothing that lies BELOW that directory. With no tools it can read nothing.
func restrictedRunBlocked(launch Spec, tools string) error {
	if tools == "" || !boundariesDeclared() {
		return nil
	}
	refuse := func(rule string) error { return &boundaryRefusal{what: launch.Label, rule: rule, show: readBlockShow} }
	paths, err := sessionProtectedPaths(launch)
	if err != nil {
		return refuse(err.Error())
	}
	if len(paths) == 0 {
		return nil
	}
	if _, err := claudeBlockSettings(readBlockOS, "", nil); err != nil {
		return refuse(err.Error())
	}
	at := resolveDir(launch.Dir)
	for _, p := range paths {
		if pathUnder(p, at) && p == resolveDir(searchDir()) {
			return refuse(fmt.Sprintf("its file tools (%s) are confined to %s, and partyline's conversation search index (%s), which is kept from sessions outside a boundary while one exists, lies below that folder", tools, launch.Dir, p))
		}
		if pathUnder(p, at) {
			return refuse(fmt.Sprintf("its file tools (%s) are confined to %s, and %s, which is in a data boundary, lies below that folder", tools, launch.Dir, p))
		}
	}
	return nil
}
