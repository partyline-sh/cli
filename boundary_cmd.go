package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"partyline.sh/partyline/internal/clispec"
)

// `ptln boundary`: declare a data boundary, add a folder to one, list them, remove a folder or a
// boundary, and ask which applies to a directory. Declaring changes ~/.partyline/boundaries.json
// and the marker in the repository's git directory, nothing else in it (boundary_cmd_add.go).

const boundaryUsage = "usage: ptln boundary add <dir> [--engines a,b] [--models p,q] [--default-model <id>] [--mcp a,b|none] [--name <text>]\n" +
	"       ptln boundary add <dir> --to <name>\n" +
	"       ptln boundary new <name> [--engines a,b] [--models p,q] [--default-model <id>] [--mcp a,b|none]\n" +
	"       ptln boundary edit <dir> | --boundary <name> [the same flags, and --mcp-add a,b --mcp-rm a,b; only those given change]\n" +
	"       ptln boundary ls [--json] | show <name> [--json] | rm <dir> | rm --boundary <name> | check [dir]\n" +
	"       ptln boundary move <session> --to <name> | restart <name> | close <session>  [--dry-run] [--yes|-y] [--plan <id>] [--json]"

func boundaryMain(args []string) {
	if err := boundaryCmd(args, os.Stdin, os.Stdout); err != nil {
		fatal(err)
	}
}

func boundaryCmd(args []string, in io.Reader, out io.Writer) error {
	sub := "ls"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "help", "-h", "--help":
		if spec, ok := clispec.Lookup("boundary"); ok {
			clispec.PrintHelp(out, spec)
		}
		return nil
	case "ls", "list":
		if len(args) > 1 || len(args) == 1 && args[0] != "--json" {
			return fmt.Errorf("%s", boundaryUsage)
		}
		return boundaryLs(boundaryActions(), len(args) == 1, out)
	case "show", "move", "restart", "close":
		return boundaryManageCmd(boundaryActions(), sub, args, in, out)
	case "check":
		return boundaryCheck(args, out)
	case "add", "new", "edit", "rm", "remove":
		flags, dirs, err := parseBoundaryFlags(args)
		if err != nil {
			return err
		}
		if !boundaryArgsFit(sub, flags, dirs) {
			return fmt.Errorf("%s", boundaryUsage)
		}
		name, named := flags["--boundary"]
		delete(flags, "--boundary")
		switch sub {
		case "add":
			return boundaryAdd(dirs[0], flags, in, out)
		case "new":
			return boundaryNew(dirs[0], flags, out)
		case "edit":
			if named {
				return boundaryEditNamed(name, flags, out)
			}
			return boundaryEdit(dirs[0], flags, out)
		}
		if named {
			return boundaryRmNamed(name, out)
		}
		return boundaryRm(dirs[0], out)
	}
	return fmt.Errorf("ptln boundary: unknown subcommand %q\n%s", sub, boundaryUsage)
}

// parseBoundaryFlags reads the flags add and edit share. A flag that was given is in the map even
// when its value is empty, which is how edit clears a field.
func parseBoundaryFlags(args []string) (flags map[string]string, dirs []string, err error) {
	flags = map[string]string{}
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch name {
		case "--engines", "--models", "--default-model", "--label", "--name", "--to", "--boundary", "--mcp", "--mcp-add", "--mcp-rm":
			if !joined {
				if i++; i >= len(args) {
					return nil, nil, fmt.Errorf("%s needs a value", name)
				}
				value = args[i]
			}
			if name == "--label" {
				name = "--name" // the older spelling
			}
			if _, twice := flags[name]; twice {
				return nil, nil, fmt.Errorf("ptln boundary: %s is given twice\n%s", name, boundaryUsage)
			}
			flags[name] = value
		default:
			if strings.HasPrefix(args[i], "-") {
				return nil, nil, fmt.Errorf("ptln boundary: unknown flag %s\n%s", args[i], boundaryUsage)
			}
			dirs = append(dirs, args[i])
		}
	}
	return flags, dirs, nil
}

func splitList(s string) []string {
	out := []string{}
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// apply sets the fields the given flags name.
func (b boundary) apply(flags map[string]string) boundary {
	if v, ok := flags["--engines"]; ok {
		b.Engines = splitList(v)
	}
	if v, ok := flags["--models"]; ok {
		b.Models = splitList(v)
	}
	if v, ok := flags["--default-model"]; ok {
		b.DefaultModel = strings.TrimSpace(v)
	}
	if v, ok := flags["--name"]; ok {
		b.Label = strings.TrimSpace(v)
	}
	return b
}

// boundaryArgsFit: the folders and flags given are a form the subcommand takes.
func boundaryArgsFit(sub string, flags map[string]string, dirs []string) bool {
	_, to := flags["--to"]
	_, named := flags["--boundary"]
	_, adding := flags["--mcp-add"]
	_, removing := flags["--mcp-rm"]
	if sub != "edit" && (adding || removing) {
		return false // a new boundary's list is given whole, with --mcp
	}
	switch sub {
	case "add":
		return len(dirs) == 1 && !named && (!to || len(flags) == 1)
	case "new":
		_, name := flags["--name"]
		return len(dirs) == 1 && !to && !named && !name
	case "edit":
		return !to && (len(dirs) == 1) != named
	}
	return !to && (len(dirs) == 1 && len(flags) == 0 || len(dirs) == 0 && named && len(flags) == 1)
}
