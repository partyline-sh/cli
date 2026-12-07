package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// Which boundary a directory is in. boundaryFor is the one answer; nothing else decides
// membership.
//
// A directory is inside a boundary when it, or any directory above it, is one of:
//   - a repository whose git common directory carries the boundary's marker (boundary_repo.go);
//   - the boundary's listed path, or a repository with the same common directory as that path
//     (a worktree, wherever it lies), or a working folder git has registered for it;
//   - a temporary copy partyline made of such a repository (the scratch record names its source).
//
// Asking every directory above covers a clone nested in a worktree and a submodule. Directories
// are compared by what they are on disk, not by how their path is spelled, so a path written in
// another case on a case-insensitive file system is the same directory.

// boundaryFor is the boundary dir is in, or nil. An error means it cannot be said that dir is
// outside every boundary: the boundaries file is unreadable or missing, a repository carries a
// marker whose policy is not in the file, or git could not be asked. A caller that gets an error
// must not treat dir as outside every boundary.
func boundaryFor(dir string) (*boundary, error) {
	b, _, err := boundaryMatch(dir)
	return b, err
}

// boundaryMatch is boundaryFor with the reason dir is inside, for `ptln boundary check`.
func boundaryMatch(dir string) (b *boundary, why string, err error) {
	set := loadBoundaries()
	if b, why, err = set.match(dir); b != nil {
		followMoved(set, b)
		boundaryRemember(b, seenAnchor(resolveDir(dir))) // it stays inside when the folder is gone
	}
	return b, why, err
}

const boundaryFixFile = "Fix or restore the file; `ptln boundary ls` shows what is wrong with it"

func (set boundarySet) match(dir string) (*boundary, string, error) {
	at, copied := resolveDir(dir), ""
	src, scratchErr := scratchSource(at)
	if src != "" {
		at, copied = resolveDir(src), "it is a temporary copy partyline made from "+src+", and "
	}
	chain := ancestors(at)
	// The marker first: it needs no boundaries file and no git.
	for _, top := range chain {
		common := repoCommonDirFS(top)
		id, present := "", false
		if common != "" {
			id, present = readBoundaryMarker(common)
		}
		if !present {
			continue
		}
		marker, repo := filepath.Join(common, boundaryMarkerName), repoTopOf(top, common)
		if set.broken != nil {
			return nil, "", fmt.Errorf("%w, and the repository %s carries a boundary marker (%s). %s", set.broken, repo, marker, boundaryFixFile)
		}
		if b := set.attached(id, repo); b != nil {
			return b, copied + insideWhy(at, top, "carries that boundary's marker ("+marker+")"), nil
		}
		return nil, "", &orphanMarker{repo: repo, common: common, id: id}
	}
	if set.broken == nil && len(set.list) == 0 {
		return nil, "", nil // nothing declared and no marker: no git is run
	}
	if set.unknown {
		return nil, "", fmt.Errorf("%w, and no list of the boundaries it declared survives, so whether %s is in a boundary is unknown. %s", set.broken, dir, boundaryFixFile)
	}
	if scratchErr != nil {
		return nil, "", scratchErr
	}
	// The repositories dir is in, asked of git wherever the file system shows one.
	var commons []string
	for _, top := range chain {
		if repoCommonDirFS(top) == "" {
			continue
		}
		common, err := gitCommonDir(top)
		if err != nil {
			return nil, "", fmt.Errorf("git could not be asked which repository %s belongs to (%v), so whether %s is in a boundary is unknown. `ptln boundary check %s` asks again", top, err, dir, dir)
		}
		commons = append(commons, common)
	}
	paths := set.paths
	if set.broken == nil {
		paths = boundaryPaths(set.list)
	}
	for i, p := range paths {
		why, err := listedWhy(at, chain, commons, p)
		switch {
		case err != nil:
			return nil, "", fmt.Errorf("%w, so whether %s is in a boundary is unknown. `ptln boundary check %s` asks again", err, dir, dir)
		case why == "":
			continue
		case set.broken != nil:
			return nil, "", fmt.Errorf("%w, and %s was in the boundary %s when it could last be read. %s", set.broken, dir, p, boundaryFixFile)
		}
		return &set.list[i], copied + why, nil
	}
	// Last: a folder once seen inside a boundary is inside it still (boundary_seen.go).
	b, why, err := set.seenIn(at, chain)
	return b, copied + why, err
}

// listedWhy says why the directory at (with the directories above it, and the repositories they
// are in) is in the boundary listed at path, or "" when it is not. A listed path that no longer
// exists matches only itself: nothing is inferred from what lies above it.
func listedWhy(at string, chain, commons []string, path string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		for _, dir := range chain {
			if dir == filepath.Clean(path) {
				return insideWhy(at, dir, "is that boundary's path, which is no longer there"), nil
			}
		}
		return "", nil
	}
	for _, dir := range chain {
		if sameOnDisk(dir, path) {
			return insideWhy(at, dir, "is that boundary's path"), nil
		}
	}
	if repoCommonDirFS(path) == "" {
		return "", nil
	}
	common, err := gitCommonDir(path)
	if err != nil {
		if len(commons) == 0 {
			return "", nil // at is in no repository, so it is no worktree of this one
		}
		return "", fmt.Errorf("git could not be asked about the boundary's repository %s (%v)", path, err)
	}
	for _, c := range commons {
		if sameOnDisk(c, common) {
			return "it is in a worktree of that repository (git common directory " + common + ")", nil
		}
	}
	for _, tree := range registeredWorktrees(common) {
		for _, dir := range chain {
			if dir == filepath.Clean(tree) || sameOnDisk(dir, tree) {
				return insideWhy(at, dir, "is a working folder git has registered for that repository"), nil
			}
		}
	}
	return "", nil
}

func insideWhy(at, dir, what string) string {
	if at == dir {
		return "it " + what
	}
	return "it is inside " + dir + ", which " + what
}

// attached is the boundary whose id a repository's marker carries. top is where that repository
// is now: when the boundary is listed at a path that no longer holds the repository, it was
// moved or renamed, and the boundary comes back with its path there (followMoved saves that).
func (set boundarySet) attached(id, top string) *boundary {
	for i := range set.list {
		b := &set.list[i]
		if id == "" || b.ID != id {
			continue
		}
		if b.Path == top || sameOnDisk(b.Path, top) {
			return b
		}
		if old, present := readBoundaryMarker(repoCommonDirFS(b.Path)); present && old == id {
			return b // the listed path still holds it: top is a copy, inside the same boundary
		}
		moved := *b
		moved.Path = top
		return &moved
	}
	return nil
}

// followMoved saves the new path of a boundary whose repository was moved, so `ptln boundary ls`
// shows where it is. The old path stays on the last-good list, which only `boundary rm` shrinks.
func followMoved(set boundarySet, b *boundary) {
	for _, listed := range set.list {
		if b.ID == "" || listed.ID != b.ID || listed.Path == b.Path {
			continue
		}
		_ = withBoundaryLock(func() error {
			now, _ := readBoundarySet()
			for j := range now.list {
				if now.broken == nil && now.list[j].ID == b.ID {
					now.list[j].Path = b.Path
					return saveBoundaries(now.list)
				}
			}
			return nil
		})
	}
}
