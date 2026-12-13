package main

import (
	"path/filepath"
)

// A repo binds itself to its Context Thread with a `.partyline.json` at the repo root
// (E3.5). It's meant to be CHECKED IN — the repo itself declares where its shared memory
// lives, so every teammate (and every parallel worktree agent) who launches a session in
// this repo auto-attaches to the same thread. Opt out per launch with --no-thread.
type repoBind struct {
	Thread string `json:"thread,omitempty"`
	// Project names the project this repo is a MEMBER of (see project_workspace.go). A project
	// spans many repos — a depot manager, an integration codebase, the services around them —
	// and its shared memory lives in one place all of them point at, so a teammate who has only
	// one of the repos still reads what the others learned.
	Project string `json:"project,omitempty"`
}

func repoBindPath(repo string) string { return filepath.Join(repo, ".partyline.json") }
