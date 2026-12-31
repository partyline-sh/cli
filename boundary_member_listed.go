package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// Membership by the folders the file lists (boundary_member.go asks the marker first). When more
// than one listed folder holds a directory, the nearest one decides: the folder lowest in the
// directory's chain of parents. So a folder listed inside another boundary's folder keeps its
// own boundary's rules whatever order the file lists them in. Where git is what places a
// directory in a listed repository (a worktree elsewhere, a working folder git registered), it
// counts as one step further out than a listed path that is that same directory.

// listedMatch is the nearest listed folder at (with the directories above it, chain) is in, and
// why. With the file unreadable, the folder is a last-good path: b is nil and path names it, for
// the caller's refusal. dir is how the caller named the directory, for the errors.
func (set boundarySet) listedMatch(dir, at string, chain []string) (b *boundary, why, path string, err error) {
	// The repositories dir is in, asked of git wherever the file system shows one.
	var commons []repoAt
	for i, top := range chain {
		if repoCommonDirFS(top) == "" {
			continue
		}
		common, err := gitCommonDir(top)
		if err != nil {
			return nil, "", "", fmt.Errorf("git could not be asked which repository %s belongs to (%v), so whether %s is in a boundary is unknown. `ptln boundary check %s` asks again", top, err, dir, dir)
		}
		commons = append(commons, repoAt{depth: i, common: common})
	}
	paths := set.paths
	if set.broken == nil {
		paths = boundaryPaths(set.list)
	}
	best := -1
	for i, p := range paths {
		w, depth, err := listedWhy(at, chain, commons, p)
		switch {
		case err != nil:
			return nil, "", "", fmt.Errorf("%w, so whether %s is in a boundary is unknown. `ptln boundary check %s` asks again", err, dir, dir)
		case w == "" || best >= 0 && depth >= best:
			continue
		}
		best, why, path = depth, w, p
		if set.broken == nil {
			b = &set.list[i]
		}
	}
	return b, why, path, nil
}

// repoAt is a repository the directory is in: the git common directory of chain[depth].
type repoAt struct {
	depth  int
	common string
}

// listedWhy says why the directory at (with the directories above it, and the repositories they
// are in) is in the boundary listed at path, or "" when it is not, and how far out the match is
// (lower is nearer). A listed path that no longer exists matches only itself: nothing is
// inferred from what lies above it.
func listedWhy(at string, chain []string, commons []repoAt, path string) (string, int, error) {
	if _, err := os.Stat(path); err != nil {
		for i, dir := range chain {
			if dir == filepath.Clean(path) {
				return insideWhy(at, dir, "is that boundary's path, which is no longer there"), 2 * i, nil
			}
		}
		return "", 0, nil
	}
	for i, dir := range chain {
		if sameOnDisk(dir, path) {
			return insideWhy(at, dir, "is that boundary's path"), 2 * i, nil
		}
	}
	if repoCommonDirFS(path) == "" {
		return "", 0, nil
	}
	common, err := gitCommonDir(path)
	if err != nil {
		if len(commons) == 0 {
			return "", 0, nil // at is in no repository, so it is no worktree of this one
		}
		return "", 0, fmt.Errorf("git could not be asked about the boundary's repository %s (%v)", path, err)
	}
	for _, c := range commons {
		if sameOnDisk(c.common, common) {
			return "it is in a worktree of that repository (git common directory " + common + ")", 2*c.depth + 1, nil
		}
	}
	for _, tree := range registeredWorktrees(common) {
		for i, dir := range chain {
			if dir == filepath.Clean(tree) || sameOnDisk(dir, tree) {
				return insideWhy(at, dir, "is a working folder git has registered for that repository"), 2*i + 1, nil
			}
		}
	}
	return "", 0, nil
}

func insideWhy(at, dir, what string) string {
	if at == dir {
		return "it " + what
	}
	return "it is inside " + dir + ", which " + what
}
