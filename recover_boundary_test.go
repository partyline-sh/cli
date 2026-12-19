package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A session that worked in a boundary's worktree, since removed, is recovered only into a folder
// inside the same boundary. The original folder is gone, so membership comes from the record of
// folders seen inside the boundary. Refused: nothing is resumed and its transcript is not copied
// under the new folder.
func TestRecoveringABoundarySessionStaysInItsBoundary(t *testing.T) {
	repo, parent, outside := blockFixture(t)
	tree := filepath.Join(parent, "secure-gone")
	gitIn(t, repo, "worktree", "add", "-q", tree)
	if b, err := boundaryFor(tree); err != nil || b == nil { // seen while it exists
		t.Fatal(b, err)
	}
	gitIn(t, repo, "worktree", "remove", tree)
	transcript := filepath.Join(t.TempDir(), "0199-session.jsonl")
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := aiSession{Tool: "claude", ID: "0199-session", Cwd: tree, storePath: transcript, resumeArgv: []string{"claude", "--resume", "0199-session"}}
	recoverInto := func(dir string) (resumedIn string) {
		t.Helper()
		popupProgram(t, func(m formModel) formModel {
			m.ok = true
			if m.kind == formAsk {
				m.answer = dir
			} else {
				m.key = 'd' // "point to new location"
			}
			return m
		})
		recoverWithResume(s, "", func(got aiSession) { resumedIn = got.Cwd })()
		return resumedIn
	}
	if got := recoverInto(outside); got != "" {
		t.Fatalf("resumed outside its boundary, in %s", got)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".claude", "projects", claudeProjectDir(outside))); !os.IsNotExist(err) {
		t.Fatalf("its transcript was copied under the outside folder: %v", err)
	}
	other := realDir(t, t.TempDir(), "other-secure")
	gitIn(t, other, "init", "-q")
	declareBoundaries(t, open(repo), open(other))
	if got := recoverInto(other); got != "" {
		t.Fatalf("resumed in another boundary, in %s", got)
	}
	inside := realDir(t, repo, "moved-here")
	if got := recoverInto(inside); got != inside {
		t.Fatalf("not resumed inside its own boundary: %q", got)
	}
}
