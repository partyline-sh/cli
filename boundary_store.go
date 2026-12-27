package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// The boundaries file and the list kept beside it.
//
// boundaries.json is the declaration: one object with a "boundaries" list, each a name, its rules
// and its folders (boundary_group.go; an older file's one-folder entries are read too, and are
// what is written while every boundary has exactly one folder: boundary_shape.go). Anything else ({}, null,
// a key twice, an unknown key, a cut-off file) cannot be read, and a file that cannot be read is
// never taken to mean "no boundaries". boundaries.last-good.json is every path a readable version
// of the file has named. It only grows when the file is read; it shrinks only through `ptln
// boundary rm`. The states:
//
//	file readable                      the boundaries are what it says
//	file absent, no list               nothing was declared in these files
//	file unreadable or absent, list    the listed paths are refused until the file is put right
//	file unreadable, no usable list    membership is unknown for every directory
//
// A repository also carries its boundary itself (the marker, boundary_repo.go), so deleting or
// emptying these files does not take a repository out of its boundary.

func boundariesPath() string     { return filepath.Join(stateDir(), "boundaries.json") }
func boundariesListPath() string { return filepath.Join(stateDir(), "boundaries.last-good.json") }

type boundaryFile struct {
	Boundaries []boundaryGroup `json:"boundaries"`
}

// boundarySet is what the two files say now.
type boundarySet struct {
	groups  []boundaryGroup // the boundaries, when the file could be read
	list    []boundary      // their folders, each with its boundary's rules (flattenGroups)
	broken  error           // why the file cannot be used; nil when it can, or when nothing was declared
	missing bool            // broken because the file is gone while a list exists
	paths   []string        // the last-good paths, when broken
	unknown bool            // broken with no usable list: membership is unknown everywhere
}

// loadBoundaries reads both files. Paths the file names that the list does not are added to the
// list; nothing is ever taken off it here.
func loadBoundaries() boundarySet {
	set, stale := readBoundarySet()
	if stale {
		_ = withBoundaryLock(func() error {
			if now, stale := readBoundarySet(); stale {
				listed, _ := readBoundaryList()
				return writeBoundaryList(unionPaths(listed, boundaryPaths(now.list)))
			}
			return nil
		})
	}
	return set
}

// readBoundaryList is the last-good list: a JSON array of paths, and nothing else.
func readBoundaryList() (listed []string, usable bool) {
	data, err := os.ReadFile(boundariesListPath())
	if err != nil || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) || json.Unmarshal(data, &listed) != nil {
		return nil, false
	}
	return listed, true
}

func unionPaths(a, b []string) []string {
	out := append([]string{}, a...)
	for _, p := range b {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// readBoundarySet is loadBoundaries without the write, for a caller that holds the lock. stale:
// the file reads and names a path the list does not.
func readBoundarySet() (set boundarySet, stale bool) {
	var data []byte
	var info os.FileInfo
	f, err := os.Open(boundariesPath())
	if err == nil {
		data, err = io.ReadAll(f)
		if err == nil {
			info, err = f.Stat()
		}
		_ = f.Close()
	}
	_, listErr := os.Stat(boundariesListPath())
	if os.IsNotExist(err) && os.IsNotExist(listErr) {
		return boundarySet{}, false
	}
	switch {
	case os.IsNotExist(err):
		set.missing = true
		set.broken = fmt.Errorf("the boundaries file %s is missing, and boundaries were declared in it before", boundariesPath())
	case err != nil:
		set.broken = fmt.Errorf("the boundaries file %s cannot be read: %v", boundariesPath(), err)
	default:
		if set.groups, err = parseBoundaryGroups(data); err != nil {
			set.broken = fmt.Errorf("the boundaries file %s cannot be read: %v", boundariesPath(), err)
		} else {
			set.groups = restoreBoundaryModes(data, set.groups, info)
		}
		set.list = flattenGroups(set.groups)
	}
	listed, usable := readBoundaryList()
	if set.broken == nil {
		return set, len(set.list) > 0 && len(unionPaths(listed, boundaryPaths(set.list))) != len(listed)
	}
	if set.missing && usable && len(listed) == 0 {
		return boundarySet{}, false // every boundary was removed with `ptln boundary rm`
	}
	if set.unknown = !usable; usable {
		set.paths = listed
	}
	return set, false
}

func boundaryPaths(list []boundary) []string {
	paths := make([]string, 0, len(list))
	for _, b := range list {
		paths = append(paths, b.Path)
	}
	return paths
}

// withBoundaryLock serializes read/modify/write of the two files across ptln processes.
func withBoundaryLock(do func() error) error {
	f, err := os.OpenFile(filepath.Join(stateDir(), "boundaries.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return do()
}

// saveBoundaries is saveBoundaryGroups for folders, each carrying its boundary (Group).
func saveBoundaries(list []boundary, drop ...string) error {
	return saveBoundaryGroups(groupsOfFlat(list), drop...)
}

// saveBoundaryGroups replaces the file, and adds its folders to the list. The caller holds the
// lock. drop are paths `ptln boundary rm` takes off the list, the only way one leaves it. The list
// is written first: a crash between the two leaves a list naming more than the file, never less.
func saveBoundaryGroups(groups []boundaryGroup, drop ...string) error {
	out, seen := make([]boundaryGroup, 0, len(groups)), map[string]bool{}
	for _, g := range groups {
		if _, err := g.validate(); err != nil {
			return err
		}
		for _, f := range g.Folders {
			if seen[f.Path] {
				return fmt.Errorf("path %q is declared twice", f.Path)
			}
			seen[f.Path] = true
		}
		out = append(out, g.tidy())
	}
	var declarations = out
	if !boundaryHasMCPAny(out) {
		declarations = legacyBoundaryGroups(out)
	}
	var file any = boundaryFile{Boundaries: declarations}
	if oldShape(out) { // the form an older ptln reads, while it can say everything (boundary_shape.go)
		file = struct {
			Boundaries []boundary `json:"boundaries"`
		}{legacyBoundaryRules(out)} // [] for none, never null
	}
	b, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	listed, _ := readBoundaryList()
	listed = slices.DeleteFunc(unionPaths(listed, boundaryPaths(flattenGroups(out))), func(p string) bool { return slices.Contains(drop, p) })
	if err := writeBoundaryList(listed); err != nil {
		return err
	}
	b = append(b, '\n')
	// Stage the declaration so metadata can name this exact write before it
	// becomes visible. Readers can still use the previous metadata generation.
	staged, err := os.CreateTemp(stateDir(), ".boundaries-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	if _, err = staged.Write(b); err != nil {
		staged.Close()
		return err
	}
	info, err := staged.Stat()
	closeErr := staged.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := saveBoundaryModes(b, out, info); err != nil {
		return err
	}
	return os.Rename(staged.Name(), boundariesPath())
}

func writeBoundaryList(paths []string) error {
	b, err := json.MarshalIndent(paths, "", "  ")
	if err != nil {
		return err
	}
	return relayPrivateFile(boundariesListPath(), append(b, '\n'))
}
