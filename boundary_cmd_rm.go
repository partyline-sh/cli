package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Removing: one folder from its boundary (rm <dir>), or a whole boundary with every folder in it
// (rm --boundary <name>). A boundary whose last folder is removed is removed with it.

// boundaryRm removes one folder, in this order: the folder from the file (and its path from the
// last-good list), then the marker in the repository and the record of folders seen inside it. A
// failure or crash after the file is written leaves a marker with no boundary in the file, which
// refuses every launch in that repository until rm is run on it again: it is never left less
// restricted than it says.
func boundaryRm(dir string, out io.Writer) error {
	return withBoundaryLock(func() error {
		set, _ := readBoundarySet()
		if set.broken != nil && (!set.missing || set.unknown) {
			return fmt.Errorf("%w. Nothing was changed; `ptln boundary ls` says how to put it right", set.broken)
		}
		// With the file gone, the paths it last named are what there is to clear.
		groups := set.groups
		for _, p := range set.paths {
			groups = append(groups, boundaryGroup{Folders: []boundaryFolder{{Path: p}}})
		}
		list := flattenGroups(groups)
		i, err := boundaryIndex(list, dir)
		var orphan *orphanMarker
		if errors.As(err, &orphan) { // a marker with no policy: the marker is all there is to remove
			if err := removeBoundaryMarker(orphan.common); err != nil {
				return err
			}
			fmt.Fprintf(out, "boundary marker removed from %s (it had no boundary in %s)\n", orphan.repo, boundariesPath())
			if rest := slices.DeleteFunc(slices.Clone(set.paths), func(p string) bool { return p == orphan.repo }); len(rest) != len(set.paths) {
				return writeBoundaryList(rest) // the file is gone and the list named it: cleared too
			}
			return nil
		}
		if err != nil {
			return err
		}
		removed, folder := list[i].Path, list[i]
		gi, fi := groupAt(groups, i)
		g := groups[gi]
		g.Folders = slices.Delete(slices.Clone(g.Folders), fi, fi+1)
		whole := len(g.Folders) == 0
		if whole {
			groups = slices.Delete(groups, gi, gi+1)
		} else {
			groups[gi] = g
		}
		if err := saveAfterRm(set, groups, removed); err != nil {
			return fmt.Errorf("%w. Nothing was changed", err)
		}
		if whole {
			fmt.Fprintf(out, "boundary removed: %s (%d left)\n", removed, len(groups))
		} else {
			fmt.Fprintf(out, "folder removed from the boundary %s: %s (%d %s left in it)\n", g.title(), removed, len(g.Folders), plural(len(g.Folders), "folder", "folders"))
		}
		return unfinishedRm(clearFolders(folder))
	})
}

// boundaryRmNamed removes a boundary and every folder in it, each as boundaryRm does.
func boundaryRmNamed(name string, out io.Writer) error {
	return withBoundaryLock(func() error {
		set, _ := readBoundarySet()
		if set.broken != nil {
			return fmt.Errorf("%w. Nothing was changed; `ptln boundary ls` says how to put it right", set.broken)
		}
		gi, err := findGroup(set.groups, name)
		if err != nil {
			return err
		}
		g := set.groups[gi]
		var removed []string
		var folders []boundary
		for _, f := range g.Folders {
			removed, folders = append(removed, f.Path), append(folders, g.rules(f))
		}
		groups := slices.Delete(slices.Clone(set.groups), gi, gi+1)
		if err := saveAfterRm(set, groups, removed...); err != nil {
			return fmt.Errorf("%w. Nothing was changed", err)
		}
		named := "no folders"
		if len(removed) > 0 {
			named = strings.Join(removed, ", ")
		}
		fmt.Fprintf(out, "boundary removed: %s (%s) (%d left)\n", g.title(), named, len(groups))
		return unfinishedRm(clearFolders(folders...))
	})
}

// boundaryMarkerRemove takes a marker out; a variable so a test can make it fail.
var boundaryMarkerRemove = removeBoundaryMarker

// clearFolders takes the marker out of each folder's repository and forgets the folders seen
// inside it, once the file no longer lists it. It says what could not be done.
func clearFolders(folders ...boundary) (left []string) {
	for _, b := range folders {
		if common := repoCommonDirFS(b.Path); common != "" {
			if err := boundaryMarkerRemove(common); err != nil {
				left = append(left, fmt.Sprintf("the marker in %s could not be removed (%v), so that repository refuses every launch until `ptln boundary rm %s` is run again", b.Path, err, quoteArg(b.Path)))
			}
		}
		if err := boundaryForget(b.ID, b.Path); err != nil {
			left = append(left, fmt.Sprintf("the record of folders seen inside %s could not be cleared (%v)", b.Path, err))
		}
	}
	return left
}

// unfinishedRm is the error for what clearFolders could not do, after the file was written.
func unfinishedRm(left []string) error {
	if len(left) == 0 {
		return nil
	}
	return fmt.Errorf("the file no longer lists it, but not everything was cleared: %s", strings.Join(left, "; "))
}

// saveAfterRm writes what is left. With the file gone only the list is written, until the last
// earlier boundary is cleared and the file is written again, empty.
func saveAfterRm(set boundarySet, groups []boundaryGroup, removed ...string) error {
	switch {
	case !set.missing:
		return saveBoundaryGroups(groups, removed...)
	case len(groups) == 0:
		return saveBoundaryGroups(nil, removed...)
	}
	return writeBoundaryList(boundaryPaths(flattenGroups(groups)))
}
