package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

// Declaring: a boundary with its first folder (add), a boundary with none yet (new), a folder
// joining a boundary (add --to), and changing a boundary's rules (edit). The ctrl-\ menu calls
// these same functions.

// changeBoundaries is one read, change and write of the file under its lock. It refuses when the
// file cannot be read: a file nobody can read is fixed by hand, never overwritten.
func changeBoundaries(change func(groups []boundaryGroup) ([]boundaryGroup, error)) error {
	return withBoundaryLock(func() error {
		set, _ := readBoundarySet()
		if set.broken != nil {
			return fmt.Errorf("%w. Nothing was changed; `ptln boundary ls` says how to put it right", set.broken)
		}
		groups, err := change(set.groups)
		if err != nil {
			return err
		}
		return saveBoundaryGroups(groups)
	})
}

func boundaryAdd(dir string, flags map[string]string, _ io.Reader, out io.Writer) error {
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
		return alreadyInError(path, b.Path)
	case errors.As(err, &orphan) && orphan.common == common:
		if orphan.id != "" {
			id = orphan.id
		}
	case err != nil:
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	to, joining := flags["--to"]
	b, err := boundary{ID: id, Path: path, Label: filepath.Base(path), EnginesMode: policyAny, ModelsMode: policyAny, Engines: []string{}, Models: []string{}}.apply(flags).applyMCP(flags)
	if err != nil {
		return fmt.Errorf("boundary not added: %w", err)
	}
	into, what := -1, "boundary not added"
	if joining {
		if into, err = findGroup(set.groups, to); err != nil {
			return fmt.Errorf("folder not added: %w", err)
		}
		b, what = set.groups[into].rules(boundaryFolder{ID: id, Path: path}), "folder not added"
	}
	if err := nestedFolderError(set.groups, path, into); err != nil {
		return fmt.Errorf("%s: %w", what, err) // before anything is asked; asked again under the lock
	}
	if _, err := b.validate(); err != nil {
		return fmt.Errorf("boundary not added: %w", err)
	}
	var group boundaryGroup
	var before, after []boundaryGroup
	err = changeBoundaries(func(groups []boundaryGroup) ([]boundaryGroup, error) {
		before = slices.Clone(groups)
		for _, have := range flattenGroups(groups) {
			if have.Path == path {
				return nil, fmt.Errorf("%s is already a boundary. Change it with `ptln boundary edit %s`", path, path)
			}
		}
		gi, what := len(groups), "boundary not added"
		if joining {
			if gi, err = findGroup(groups, to); err != nil {
				return nil, fmt.Errorf("folder not added: %w", err)
			}
			what = "folder not added"
		} else if b.Label != "" {
			if _, explicit := flags["--name"]; !explicit {
				b.Label = boundaryFolderName(groups, path)
			}
			if err := checkGroupName(groups, -1, b.Label); err != nil {
				return nil, fmt.Errorf("boundary not added: %w", err)
			}
		}
		if err := nestedFolderError(groups, path, gi); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		// The marker first: a crash after it leaves a repository that refuses every launch
		// until add is run again, never one that is declared and unmarked.
		if common != "" {
			if err := writeBoundaryMarker(common, id); err != nil {
				return nil, fmt.Errorf("boundary not added: the marker could not be written into the repository: %w", err)
			}
		}
		folder := boundaryFolder{ID: id, Path: path}
		if joining {
			groups[gi].Folders = append(groups[gi].Folders, folder)
		} else {
			groups = append(groups, groupsOfFlat([]boundary{b})...)
		}
		group, after = groups[gi], groups
		return groups, nil
	})
	if err != nil {
		return err
	}
	head := "boundary added"
	if joining {
		head = "folder added to the boundary " + group.title()
	}
	if common == "" {
		fmt.Fprintf(out, "%s (directory):\n%sThis directory is not a git repository, so no marker is written into it: the boundary rests on %s alone.\n", head, group.describe(), boundariesPath())
	} else {
		fmt.Fprintf(out, "%s (repository, with its worktrees; marker %s):\n%s", head, filepath.Join(common, boundaryMarkerName), group.describe())
	}
	// Every working tree it has now, and the one it was declared from (which git cannot name
	// from a separate git directory), stay inside it from here on (boundary_seen.go).
	trees, _ := boundaryCopies(path)
	boundaryRemember(&b, append(trees, seenAnchor(resolveDir(dir)))...)
	boundaryFormNote(before, after, out)
	// Report configured servers and how to allow them only for a limited policy.
	if group.MCPMode != policyAny {
		mcpAddReport(boundary{ID: id, Path: path}, group.MCP, out)
	}
	boundaryRevokeQueued(out)   // what is queued for the phone from it
	searchPurgeForBoundary(out) // its sessions' conversations in the search index
	uncoveredSessions(out)      // running sessions the read block does not cover yet
	return nil
}

// boundaryNew declares a boundary with its rules and no folder yet. It covers nothing until a
// folder joins it (`add <dir> --to <name>`, or B in the ctrl-\ menu).
func boundaryNew(name string, flags map[string]string, out io.Writer) error {
	var g boundaryGroup
	var before []boundaryGroup
	err := changeBoundaries(func(groups []boundaryGroup) ([]boundaryGroup, error) {
		before = slices.Clone(groups)
		var err error
		if g, err = boundaryNewGroup(groups, name, flags); err != nil {
			return nil, err
		}
		return append(groups, g), nil
	})
	if err == nil {
		fmt.Fprintf(out, "boundary added, with no folder yet:\n%s", g.tidy().describe())
		boundaryFormNote(before, append(slices.Clone(before), g), out)
	}
	return err
}

// boundaryNewGroup is the boundary `new` would add to groups, or why it is refused. The web page
// asks it before showing what a new boundary's folders would restart, so it refuses the same way.
func boundaryNewGroup(groups []boundaryGroup, name string, flags map[string]string) (boundaryGroup, error) {
	name = strings.TrimSpace(name)
	b, err := boundary{EnginesMode: policyAny, ModelsMode: policyAny, Engines: []string{}, Models: []string{}}.apply(flags).applyMCP(flags)
	if err != nil {
		return boundaryGroup{}, fmt.Errorf("boundary not added: %w", err)
	}
	g := boundaryGroup{Name: name, Engines: b.Engines, Models: b.Models, DefaultModel: b.DefaultModel, MCP: b.MCP, EnginesMode: b.EnginesMode, ModelsMode: b.ModelsMode, MCPMode: b.MCPMode}
	if err := checkGroupName(groups, -1, name); err != nil {
		return boundaryGroup{}, fmt.Errorf("boundary not added: %w", err)
	}
	if _, err := g.validate(); err != nil {
		return boundaryGroup{}, fmt.Errorf("boundary not added: %w", err)
	}
	return g, nil
}

// boundaryIndex finds the folder dir names: by its path as written (which also finds one whose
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
