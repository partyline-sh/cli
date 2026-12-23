package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A boundary is the repository: its worktrees wherever they lie and the copies partyline makes of
// it are inside; a neighbour and the parent directory are not.
func TestBoundaryMembershipCountsWorktreesAndSnapshots(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo, _ := loopRepo(t)
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	root, _, err := boundaryRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	// Declared in the file only, with no marker: this is membership by listed path and common
	// directory. The marker has its own tests (boundary_marker_test.go).
	declareBoundaries(t, boundary{Path: root, Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}})

	elsewhere := filepath.Join(t.TempDir(), ".partyline-worktrees", "feature")
	git(repo, "worktree", "add", "-q", "-b", "feature", elsewhere)
	jobsTree := filepath.Join(home, ".partyline", "jobs", "worktrees", "run-1")
	git(repo, "worktree", "add", "-q", "--detach", jobsTree)
	snap, err := takeSnapshot(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Cleanup()
	if _, err := os.Stat(filepath.Join(snap.Dir, ".git")); err == nil {
		t.Fatal("the snapshot has a git link; this test is about a copy that has none")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(snap.Dir, link); err != nil {
		t.Fatal(err)
	}
	repoLink := filepath.Join(t.TempDir(), "repo-link")
	if err := os.Symlink(repo, repoLink); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	sibling := initRepo(t)
	plain := t.TempDir()

	worktree := "it is in a worktree of that repository (git common directory " + filepath.Join(root, ".git") + ")"
	copy := "it is a temporary copy partyline made from " + repo + ", and it is that boundary's path"
	for _, c := range []struct{ name, dir, why string }{
		{"the repository", repo, "it is that boundary's path"},
		{"a directory in it", filepath.Join(repo, "pkg", "deep"), "it is inside " + root + ", which is that boundary's path"},
		{"a .. path", repo + "/pkg/deep/../..", "it is that boundary's path"},
		{"a .. path through a worktree", elsewhere + "/../feature", worktree},
		{"a linked worktree elsewhere", elsewhere, worktree},
		{"a jobs worktree", jobsTree, worktree},
		{"a symlink to the repository", repoLink, "it is that boundary's path"},
		{"a snapshot", snap.Dir, copy},
		{"a file's folder in the snapshot", filepath.Dir(filepath.Join(snap.Dir, "main.go")), copy},
		{"a symlink to the snapshot", link, copy},
		{"a .. path in the snapshot", snap.Dir + "/../" + filepath.Base(snap.Dir), copy},
		{"a directory that is gone", filepath.Join(elsewhere, "removed", "later"), worktree},
	} {
		b, why, err := boundaryMatch(c.dir)
		if err != nil || b == nil || b.Path != root || why != c.why {
			t.Errorf("%s (%s): boundary %+v, why %q, err %v; want %s because %q", c.name, c.dir, b, why, err, root, c.why)
		}
		if again, err := boundaryFor(c.dir); err != nil || again == nil || again.Path != root {
			t.Errorf("%s: boundaryFor = %+v, %v", c.name, again, err)
		}
	}
	for _, c := range []struct{ name, dir string }{
		{"a sibling repository", sibling},
		{"the parent", filepath.Dir(root)},
		{"a .. path to the parent", repo + "/.."},
		{"a plain directory", plain},
		{"a scratch folder that copies nothing", mustScratch(t)},
		{"the home directory", home},
	} {
		if b, err := boundaryFor(c.dir); b != nil || err != nil {
			t.Errorf("%s (%s) is in a boundary: %+v, %v", c.name, c.dir, b, err)
		}
	}

	// The copy stays inside when the file can no longer be read.
	if err := os.WriteFile(boundariesPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{repo, elsewhere, jobsTree, snap.Dir, link} {
		if _, err := boundaryFor(dir); err == nil || !strings.Contains(err.Error(), "was in the boundary "+root) {
			t.Errorf("%s with an unreadable file: %v", dir, err)
		}
	}
	if _, err := boundaryFor(sibling); err != nil {
		t.Errorf("the sibling with an unreadable file: %v", err)
	}
}

func mustScratch(t *testing.T) string {
	t.Helper()
	dir, release, err := newScratch("ptln-x-*", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return dir
}

// A boundary on a directory that is not a repository is its resolved path and what is under it.
func TestBoundaryOnAPlainDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	root, common, err := boundaryRoot(dir)
	if err != nil || common != "" {
		t.Fatalf("boundaryRoot = %s, %q, %v", root, common, err)
	}
	declareBoundaries(t, boundary{Path: root, Engines: []string{}, Models: []string{}})
	_ = os.MkdirAll(filepath.Join(dir, "a"), 0o755)
	if _, why, _ := boundaryMatch(dir); why != "it is that boundary's path" {
		t.Errorf("the directory: %q", why)
	}
	if _, why, _ := boundaryMatch(filepath.Join(dir, "a")); why != "it is inside "+root+", which is that boundary's path" {
		t.Errorf("a directory under it: %q", why)
	}
	if b, _ := boundaryFor(dir + "-other"); b != nil {
		t.Error("a directory whose name only starts the same is inside")
	}
	if _, _, err := boundaryRoot(filepath.Join(dir, "missing")); err == nil || err.Error() != filepath.Join(dir, "missing")+" is not a directory" {
		t.Errorf("boundaryRoot of a missing directory: %v", err)
	}
}

// `add` from a worktree declares the repository, not the worktree.
func TestBoundaryRootOfAWorktreeIsItsRepository(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	tree := filepath.Join(t.TempDir(), "tree")
	if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", "side", tree).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	want, _ := filepath.EvalSymlinks(repo)
	for _, dir := range []string{repo, tree, filepath.Join(repo, "memory")} {
		if got, common, err := boundaryRoot(dir); err != nil || common != filepath.Join(want, ".git") || got != want {
			t.Errorf("boundaryRoot(%s) = %s, %q, %v; want %s", dir, got, common, err, want)
		}
	}
}
