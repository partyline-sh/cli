package main

import (
	"strings"

	"partyline.sh/partyline/internal/gitwt"
)

// Making a session's worktree. Where the file system can clone files without copying them, the
// worktree's files are cloned from the checkout it is made from (internal/gitwt/clone.go), and
// the dependency and build folders git ignores there (node_modules, .venv, target, ...) come
// with it, so the session can build at once.
//
// The folders are on by default; `worktree_dependencies: false` in ~/.partyline/settings.json
// turns them off, and `ptln new --deps` or `--no-deps` decides for one worktree. They are only
// ever cloned: on a file system that cannot, none are brought, whatever was asked.

// worktreeDepsAsked is what --deps or --no-deps said for this process; nil is the setting.
var worktreeDepsAsked *bool

// worktreeDeps reports whether a new worktree takes the ignored dependency folders.
func worktreeDeps() bool {
	if worktreeDepsAsked != nil {
		return *worktreeDepsAsked
	}
	if s, err := loadSettings(); err == nil && s.WorktreeDependencies != nil {
		return *s.WorktreeDependencies
	}
	return true
}

// createWorktree makes the worktree for name beside repo, from base when given, and returns it
// with the lines that say how its files got there.
func createWorktree(repo, name, base string) (gitwt.Result, []string, error) {
	res, err := gitwt.CreateWith(repo, name, base, gitwt.Options{Deps: worktreeDeps()})
	return res, worktreeNotes(res), err
}

// worktreeNotes is what to tell the person about a new worktree beyond its path: the folders
// that came with it, and why it was checked out when it could have been cloned.
func worktreeNotes(res gitwt.Result) []string {
	var notes []string
	if res.Blocker != "" {
		notes = append(notes, "checked out by git, not cloned: "+res.Blocker)
	}
	if len(res.Deps) > 0 {
		notes = append(notes, "with "+strings.Join(res.Deps, ", ")+" (cloned from this checkout; no disk used until a file changes)")
	}
	return notes
}
