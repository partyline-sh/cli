package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"partyline.sh/partyline/internal/clispec"
)

// `ptln boundary`: declare a data boundary, list them, remove one, and ask which applies to a
// directory. The commands change ~/.partyline/boundaries.json and nothing in any repository.

const boundaryUsage = "usage: ptln boundary add <dir> [--engines a,b] [--models p,q] [--default-model <id>] [--label <text>]\n" +
	"       ptln boundary edit <dir> [the same flags; only those given change]\n" +
	"       ptln boundary ls | rm <dir> | check [dir]"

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
		return boundaryLs(out)
	case "check":
		return boundaryCheck(args, out)
	case "add", "edit", "rm", "remove":
		flags, dirs, err := parseBoundaryFlags(args)
		if err != nil {
			return err
		}
		if len(dirs) != 1 || (sub == "rm" || sub == "remove") && len(flags) > 0 {
			return fmt.Errorf("%s", boundaryUsage)
		}
		switch sub {
		case "add":
			return boundaryAdd(dirs[0], flags, in, out)
		case "edit":
			return boundaryEdit(dirs[0], flags, out)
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
		case "--engines", "--models", "--default-model", "--label":
			if !joined {
				if i++; i >= len(args) {
					return nil, nil, fmt.Errorf("%s needs a value", name)
				}
				value = args[i]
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
	if v, ok := flags["--label"]; ok {
		b.Label = strings.TrimSpace(v)
	}
	return b
}

// changeBoundaries is one read, change and write of the file under its lock. It refuses when the
// file cannot be read: a file nobody can read is fixed by hand, never overwritten.
func changeBoundaries(change func(list []boundary) ([]boundary, error)) error {
	return withBoundaryLock(func() error {
		set, _ := readBoundarySet()
		if set.broken != nil {
			return fmt.Errorf("%w. Nothing was changed; `ptln boundary ls` says how to put it right", set.broken)
		}
		list, err := change(set.list)
		if err != nil {
			return err
		}
		return saveBoundaries(list)
	})
}

func boundaryAdd(dir string, flags map[string]string, in io.Reader, out io.Writer) error {
	path, common, err := boundaryRoot(dir)
	if err != nil {
		return err
	}
	// Refused before anything is asked or written: a boundary already there, a file that cannot
	// be read. A marker with no policy is the one state add repairs: it keeps the marker's id.
	set := loadBoundaries()
	id := newBoundaryID()
	var orphan *orphanMarker
	switch b, _, err := set.match(path); {
	case b != nil:
		return fmt.Errorf("%s is already in the boundary %s. Change it with `ptln boundary edit %s`", path, b.Path, b.Path)
	case errors.As(err, &orphan) && orphan.common == common:
		if orphan.id != "" {
			id = orphan.id
		}
	case err != nil:
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	b := boundary{ID: id, Path: path, Engines: []string{}, Models: []string{}}.apply(flags)
	if len(flags) == 0 {
		if b, err = askBoundary(b, in, out); err != nil {
			return err
		}
	}
	if _, err := b.validate(); err != nil {
		return fmt.Errorf("boundary not added: %w", err)
	}
	err = changeBoundaries(func(list []boundary) ([]boundary, error) {
		for _, have := range list {
			if have.Path == path {
				return nil, fmt.Errorf("%s is already a boundary. Change it with `ptln boundary edit %s`", path, path)
			}
		}
		// The marker first: a crash after it leaves a repository that refuses every launch
		// until add is run again, never one that is declared and unmarked.
		if common != "" {
			if err := writeBoundaryMarker(common, id); err != nil {
				return nil, fmt.Errorf("boundary not added: the marker could not be written into the repository: %w", err)
			}
		}
		return append(list, b), nil
	})
	if err != nil {
		return err
	}
	if common == "" {
		fmt.Fprintf(out, "boundary added (directory):\n%sThis directory is not a git repository, so no marker is written into it: the boundary rests on %s alone.\n", b.describe(), boundariesPath())
	} else {
		fmt.Fprintf(out, "boundary added (repository, with its worktrees; marker %s):\n%s", filepath.Join(common, boundaryMarkerName), b.describe())
	}
	// Every working tree it has now, and the one it was declared from (which git cannot name
	// from a separate git directory), stay inside it from here on (boundary_seen.go).
	trees, _ := boundaryCopies(path)
	boundaryRemember(&b, append(trees, seenAnchor(resolveDir(dir)))...)
	boundaryRevokeQueued(out) // what is queued for the phone from it
	uncoveredSessions(out)    // running sessions the read block does not cover yet
	return nil
}

func boundaryEdit(dir string, flags map[string]string, out io.Writer) error {
	if len(flags) == 0 {
		return fmt.Errorf("ptln boundary edit: nothing to change\n%s", boundaryUsage)
	}
	var edited boundary
	err := changeBoundaries(func(list []boundary) ([]boundary, error) {
		i, err := boundaryIndex(list, dir)
		if err != nil {
			return nil, err
		}
		edited = list[i].apply(flags)
		if _, err := edited.validate(); err != nil {
			return nil, fmt.Errorf("boundary not changed: %w", err)
		}
		list[i] = edited
		return list, nil
	})
	if err == nil {
		fmt.Fprintf(out, "boundary changed:\n%s", edited.describe())
		uncoveredSessions(out)
	}
	return err
}

// boundaryIndex finds the boundary dir names: by its path as written (which also finds one whose
// path is no longer there), else the one dir is in.
func boundaryIndex(list []boundary, dir string) (int, error) {
	abs, _ := filepath.Abs(dir)
	for i, b := range list {
		if b.Path == abs || b.Path == resolveDir(dir) {
			return i, nil
		}
	}
	b, _, err := boundarySet{list: list}.match(dir)
	if err != nil {
		return 0, err
	}
	for i := range list {
		if b != nil && (list[i].Path == b.Path || b.ID != "" && list[i].ID == b.ID) {
			list[i].Path = b.Path // where its repository is now, if it was moved
			return i, nil
		}
	}
	return 0, fmt.Errorf("%s is not in a boundary. `ptln boundary ls` lists them", abs)
}
