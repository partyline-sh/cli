package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"partyline.sh/partyline/internal/clispec"
)

// newArgs is what `ptln new` was asked for.
type newArgs struct {
	pos                 []string // engine, then an optional directory
	worktree, goal      string
	model               string
	setModel            bool // --model was given, even with an empty id
	noThread, withState bool
	deps                *bool // --deps or --no-deps; nil is the setting
	keepGoing           int
}

// parseNewArgs reads `ptln new`'s own flags. Nothing is passed on to the engine: --model is
// translated to the engine's flag by partyline (session_model.go), it is not a pass-through.
func parseNewArgs(args []string) newArgs {
	var n newArgs
	for i := 0; i < len(args); i++ {
		if v, ok := strings.CutPrefix(args[i], "--model="); ok {
			n.model, n.setModel = v, true
			continue
		}
		switch args[i] {
		case "--model":
			// The next argument is the id whatever it looks like, so `--model -x` is refused as a
			// bad id instead of -x being read as something else.
			n.model, n.setModel = "", true
			if i++; i < len(args) {
				n.model = args[i]
			}
			continue
		case "--thread":
			// Context threads were removed. Accepted so an old alias or script does not break;
			// the value is dropped, and said so, rather than silently honoured.
			if i++; i < len(args) {
				fmt.Fprintln(os.Stderr, "ptln: --thread is ignored — context threads were removed; this repo's facts in memory/ reach the session instead")
			}
			continue
		case "--worktree", "--wt":
			if i++; i < len(args) {
				n.worktree = strings.TrimSpace(args[i])
			}
			continue
		case "--no-thread":
			n.noThread = true
			continue
		case "--with-state":
			n.withState = true
			continue
		case "--deps", "--no-deps":
			on := args[i] == "--deps"
			n.deps = &on
			continue
		case "--keep-going":
			if i++; i < len(args) {
				n.keepGoing, _ = strconv.Atoi(strings.TrimSpace(args[i]))
			}
			continue
		case "--goal":
			if i++; i < len(args) {
				n.goal = args[i]
			}
			continue
		}
		n.pos = append(n.pos, args[i])
	}
	return n
}

// check refuses a request that cannot be started, before tmux is touched or a worktree is made.
func (n newArgs) check() error {
	if len(n.pos) == 0 {
		return fmt.Errorf("usage: ptln new <claude|codex|gemini|opencode|goose|antigravity> [dir] [--model <id>] [--worktree <name> [--with-state] [--deps|--no-deps]] [--keep-going N] [--goal <text>]")
	}
	if n.setModel {
		return checkSessionModel(n.pos[0], n.model)
	}
	return nil
}

// llmsNew starts a FRESH session of an engine in the mux — the new-session counterpart to
// resuming. `ptln llms new <engine> [dir] [--model <id>] [--worktree <name>] [--keep-going N]`.
func llmsNew(args []string) {
	// `new` passes arguments after the engine to the engine, so the dispatcher leaves --help alone.
	// Before the engine there is nothing to pass it to, and "unknown tool --help" was the answer.
	if len(args) > 0 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		if spec, ok := clispec.Lookup("new"); ok {
			clispec.PrintHelp(os.Stdout, spec)
		}
		return
	}
	n := parseNewArgs(args)
	if err := n.check(); err != nil {
		fatal(err)
	}
	if err := requireTmux(); err != nil {
		fatal(err)
	}
	dir, _ := os.Getwd()
	if len(n.pos) > 1 && strings.TrimSpace(n.pos[1]) != "" {
		if abs, err := filepath.Abs(n.pos[1]); err == nil {
			dir = abs
		}
	}
	// A data boundary's refusal comes before a worktree is made. The launch asks again (tmuxMerge).
	if bin := launcherEngineBin(n.pos[0]); bin != "" {
		if ask, err := startOnModel(Spec{Label: n.pos[0], Argv: []string{bin}, Dir: dir}, n.model); err == nil {
			if err := boundaryAllowsLaunch(&ask); err != nil {
				fatal(err)
			}
		}
	}
	worktreeDepsAsked = n.deps
	spec, err := newSessionSpec(n.pos[0], dir, "", n.worktree, n.goal, n.withState, n.noThread, n.keepGoing)
	if err != nil {
		fatal(err)
	}
	if spec, err = startOnModel(spec, n.model); err != nil {
		fatal(err)
	}
	if err := runLLMSApp([]Spec{spec}); err != nil {
		fatal(err)
	}
}
