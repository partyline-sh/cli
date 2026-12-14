package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"partyline.sh/partyline/internal/clispec"
)

// `ptln loop backlog`: list, add, edit, start and remove what waits to be started. Nothing here
// changes the order: a new item goes to the bottom of its repository's list.

const backlogUsage = `usage: ptln loop backlog ls [--repo <dir>] [--json]
       ptln loop backlog add --title <text> [--idea <text> | --brief <file> [--brief <file> ...] [--checks "<cmd>" ...] [--config <file>]] [--repo <dir>]
       ptln loop backlog edit <id> [--title <text>] [--idea <text> | --brief <file>] [--checks "<cmd>" ...] [--config <file>]
       ptln loop backlog start <id>
       ptln loop backlog auto (on|off) [--own-session [claude|codex]] [--repo <dir>]
       ptln loop backlog listen
       ptln loop backlog rm <id>`

func loopBacklogMain(args []string) {
	if err := loopBacklog(args, os.Stdout); err != nil {
		fatal(err)
	}
}

// loopBacklog runs one backlog command and returns its error, so the tests call what the CLI calls.
func loopBacklog(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", backlogUsage)
	}
	f, err := parseBacklogFlags(args[1:])
	if err != nil {
		return err
	}
	switch args[0] {
	case "ls":
		return backlogList(f, out)
	case "add":
		return backlogAddCmd(f, out)
	case "edit":
		return backlogEditCmd(f, out)
	case clispec.LoopStart:
		if len(f.rest) != 1 {
			return fmt.Errorf("usage: ptln loop backlog start <id>")
		}
		who := callingSession()
		cwd, _ := os.Getwd()
		_, said, err := backlogStart(f.rest[0], &who, cwd)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, said)
		return nil
	case "auto":
		return backlogAutoCmd(f, out)
	case clispec.LoopListen:
		if len(args) != 1 {
			return fmt.Errorf("usage: ptln loop backlog listen")
		}
		return backlogListen(out)
	case "rm":
		if len(f.rest) != 1 {
			return fmt.Errorf("usage: ptln loop backlog rm <id>")
		}
		if err := backlogRemove(f.rest[0]); err != nil {
			return err
		}
		fmt.Fprintf(out, "removed %s from the backlog\n", termSafe(f.rest[0]))
		return nil
	case "-h", "--help":
		fmt.Fprintln(out, backlogUsage)
		return nil
	}
	return fmt.Errorf("unknown loop backlog command %q\n%s", args[0], backlogUsage)
}

type backlogFlags struct {
	title, idea, repo, config string
	titleSet, ideaSet, json   bool
	own                       bool     // auto on --own-session
	ownEngine                 string   // the engine named with it, "" for none
	briefs, checks, rest      []string // the brief files as named, the check commands, and what is left
}

func parseBacklogFlags(args []string) (backlogFlags, error) {
	var f backlogFlags
	for i := 0; i < len(args); i++ {
		flag := args[i]
		value := func() (string, error) {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", flag)
			}
			i++
			return args[i], nil
		}
		var err error
		switch flag {
		case "--json":
			f.json = true
		case "--title":
			f.title, err = value()
			f.title, f.titleSet = strings.TrimSpace(f.title), true
		case "--idea":
			f.idea, err = value()
			f.ideaSet = true
		case "--own-session":
			// Its engine is optional: the next word, unless that is another flag.
			f.own = true
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				i++
				f.ownEngine = args[i]
			}
		case "--repo":
			f.repo, err = value()
		case "--config":
			f.config, err = value()
		case "--brief":
			var v string
			v, err = value()
			f.briefs = append(f.briefs, v)
		case "--checks":
			var v string
			v, err = value()
			f.checks = append(f.checks, v)
		default:
			if strings.HasPrefix(flag, "--") {
				return f, fmt.Errorf("unknown flag %q\n%s", flag, backlogUsage)
			}
			f.rest = append(f.rest, flag)
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}
