package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// The folders that have been seen inside each boundary: every working tree of its repository
// when it was declared, and every working tree a session, a copy or a check was later found in.
//
// Membership is otherwise read from what is on disk now, and text outlives its folder: a chat
// message or a queued delivery written in a worktree is still that boundary's text after `git
// worktree remove`. A repository made with a separate git directory has a working tree git
// itself cannot name from the repository. So a folder once seen inside a boundary stays inside
// it, whether or not it still exists, until `ptln boundary rm` (boundary_member.go asks here
// last), and it is kept from sessions outside the boundary while it exists (boundary_protect.go).
//
// The record is boundaries.seen.json, beside the boundaries file and written under its lock:
// the boundary's id (its path when it has none) to the folders. It only grows, except in `rm`.

func boundariesSeenPath() string { return filepath.Join(stateDir(), "boundaries.seen.json") }

func seenKey(b *boundary) string {
	if b.ID != "" {
		return b.ID
	}
	return b.Path
}

// readBoundariesSeen is the record; a missing or unreadable one is empty.
func readBoundariesSeen() map[string][]string {
	seen := map[string][]string{}
	if b, err := os.ReadFile(boundariesSeenPath()); err == nil {
		_ = json.Unmarshal(b, &seen)
	}
	return seen
}

// boundaryRemember records folders as seen inside b. It writes only when one is new.
func boundaryRemember(b *boundary, folders ...string) {
	key, have := seenKey(b), readBoundariesSeen()
	isNew := func(f string) bool { return f != "" && f != b.Path && !slices.Contains(have[key], f) }
	if !slices.ContainsFunc(folders, isNew) {
		return
	}
	_ = withBoundaryLock(func() error {
		seen := readBoundariesSeen()
		for _, f := range folders {
			if f != "" && f != b.Path && !slices.Contains(seen[key], f) {
				seen[key] = append(seen[key], f)
			}
		}
		out, err := json.MarshalIndent(seen, "", "  ")
		if err != nil {
			return err
		}
		return relayPrivateFile(boundariesSeenPath(), append(out, '\n'))
	})
}

// boundaryForget drops the record of a removed boundary. The caller holds the lock.
func boundaryForget(keys ...string) error {
	seen := readBoundariesSeen()
	for _, k := range keys {
		delete(seen, k)
	}
	out, _ := json.MarshalIndent(seen, "", "  ")
	return relayPrivateFile(boundariesSeenPath(), append(out, '\n'))
}

// seenAnchor is the folder to remember for a directory found inside a boundary: the top of the
// repository it is in (a working tree), else the directory itself.
func seenAnchor(at string) string {
	for _, dir := range ancestors(at) {
		if repoCommonDirFS(dir) != "" {
			return dir
		}
	}
	return at
}

// seenIn is the boundary a directory with these ancestors was seen inside, with the reason.
// While the boundaries file cannot be read, a folder on any record cannot be said to be outside.
func (set boundarySet) seenIn(at string, chain []string) (*boundary, string, error) {
	seen := readBoundariesSeen()
	for i := range set.list {
		for _, folder := range seen[seenKey(&set.list[i])] {
			if slices.Contains(chain, folder) {
				return &set.list[i], insideWhy(at, folder, "was seen inside that boundary (a working tree or copy of it, which may since have been removed)"), nil
			}
		}
	}
	if set.broken != nil {
		for _, folders := range seen {
			for _, folder := range folders {
				if slices.Contains(chain, folder) {
					return nil, "", fmt.Errorf("%w, and %s was seen inside a boundary when it could last be read. %s", set.broken, folder, boundaryFixFile)
				}
			}
		}
	}
	return nil, "", nil
}

// seenFolders is the folders on b's record that still exist.
func seenFolders(b *boundary) []string {
	var out []string
	for _, f := range readBoundariesSeen()[seenKey(b)] {
		if _, err := os.Stat(f); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// recoverInBoundary refuses to recover a session whose original folder was in a boundary into a
// folder that is not in the same boundary: its history is that boundary's text, and resuming it
// elsewhere would hand that history to whatever is started there. The original folder is
// usually gone, which is why this asks the record of folders seen inside each boundary. The
// engine and model are then decided by the launch rule, as for any session.
func recoverInBoundary(s aiSession, dir string) error {
	if s.Cwd == "" {
		return nil // the engine recorded no folder for it: only the new folder's rule applies
	}
	was, err := boundaryFor(s.Cwd)
	if err != nil {
		return fmt.Errorf("not recovering this session: %v", err)
	}
	if was == nil {
		return nil
	}
	now, err := boundaryFor(dir)
	if err != nil {
		return fmt.Errorf("not recovering this session: %v", err)
	}
	if now == nil || now.Path != was.Path {
		return fmt.Errorf("not recovering this session into %s: it worked in %s, which is in the boundary %s, and a boundary's session is recovered only into a folder inside the same boundary. `ptln boundary check %s` shows the boundary", dir, s.Cwd, was.Path, s.Cwd)
	}
	return nil
}
