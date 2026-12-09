package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"partyline.sh/partyline/internal/gitwt"
)

// A worktree whose files were cloned is a worktree like any other to a boundary: git made its
// link to the repository, so it is inside for the same reason as one git checked out, the
// folders cloned into it are inside with it, and it goes on the record of folders seen.
func TestClonedWorktreeIsInsideItsRepositorysBoundary(t *testing.T) {
	for _, kind := range []string{"marked", "listed"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			var root string
			if kind == "marked" {
				root, _, _ = markedRepo(t)
			} else {
				root, _ = listedRepo(t)
			}
			// An ignored dependency folder holding a repository of its own.
			if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("secret.env\nnode_modules/\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitT(t, root, "commit", "-q", "-am", "ignore node_modules")
			pkg := filepath.Join(root, "node_modules", "pkg")
			if err := os.MkdirAll(pkg, 0o755); err != nil {
				t.Fatal(err)
			}
			gitT(t, pkg, "init", "-q")

			plain := filepath.Join(resolveDir(t.TempDir()), "plain")
			gitT(t, root, "worktree", "add", "-q", "-b", "plain", plain)
			_, wantWhy, err := boundaryMatch(plain)
			if err != nil {
				t.Fatal(err)
			}

			on := true
			worktreeDepsAsked = &on
			t.Cleanup(func() { worktreeDepsAsked = nil })
			res, _, err := createWorktree(root, "cloned", "")
			if err != nil {
				t.Fatal(err)
			}
			cow := gitwt.CloneAvailable(root, filepath.Dir(res.Path))
			t.Logf("copy-on-write clone available here: %v; report %+v", cow, res.Report)
			if res.Cloned != cow || (len(res.Deps) == 1) != cow {
				t.Fatalf("report: %+v (clone available: %v)", res.Report, cow)
			}
			if fi, err := os.Lstat(filepath.Join(res.Path, ".git")); err != nil || !fi.Mode().IsRegular() {
				t.Fatalf("the worktree's .git is not the link git wrote: %v", err)
			}
			b, why, err := boundaryMatch(res.Path)
			if err != nil || b == nil || b.Path != root || why != wantWhy {
				t.Fatalf("the worktree: %+v, %q, %v\nwant the reason of a checked-out worktree: %q", b, why, err, wantWhy)
			}
			inside := []string{filepath.Join(res.Path, "memory")}
			if cow {
				inside = append(inside, filepath.Join(res.Path, "node_modules", "pkg"))
			}
			for _, dir := range inside {
				if b, err := boundaryFor(dir); err != nil || b == nil || b.Path != root {
					t.Fatalf("%s: %+v, %v", dir, b, err)
				}
				if err := boundaryAllowsLaunch(&Spec{Argv: []string{"claude"}, Dir: dir}); err == nil {
					t.Fatalf("claude started in %s", dir)
				}
			}
			if seen := readBoundariesSeen()[seenKey(b)]; !slices.Contains(seen, res.Path) || !slices.Contains(seen, plain) {
				t.Fatalf("seen inside the boundary: %v, want %s and %s", seen, res.Path, plain)
			}
			if tops := registeredWorktrees(filepath.Join(root, ".git")); !slices.Contains(tops, res.Path) {
				t.Fatalf("git's registered worktrees: %v", tops)
			}
			// Still inside once it is removed, as any worktree is.
			if err := gitwt.Remove(root, res.Path); err != nil {
				t.Fatal(err)
			}
			if b, err := boundaryFor(res.Path); err != nil || b == nil || b.Path != root {
				t.Fatalf("after removal: %+v, %v", b, err)
			}
		})
	}
}

// --deps and --no-deps decide for one worktree; otherwise worktree_dependencies in the
// settings does, and unset is on.
func TestWorktreeDependenciesFlagAndSetting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Cleanup(func() { worktreeDepsAsked = nil })
	if !worktreeDeps() {
		t.Fatal("unset should be on")
	}
	off := false
	if err := writeSettings(loopSettings{WorktreeDependencies: &off}); err != nil {
		t.Fatal(err)
	}
	if worktreeDeps() {
		t.Fatal("worktree_dependencies: false was not read")
	}
	if n := parseNewArgs([]string{"claude", "--worktree", "x", "--deps"}); n.deps == nil || !*n.deps || len(n.pos) != 1 {
		t.Fatalf("--deps: %+v", n)
	} else if worktreeDepsAsked = n.deps; !worktreeDeps() {
		t.Fatal("--deps did not win over the setting")
	}
	if n := parseNewArgs([]string{"claude", "--no-deps"}); n.deps == nil || *n.deps {
		t.Fatalf("--no-deps: %+v", n)
	}
	if n := parseNewArgs([]string{"claude"}); n.deps != nil {
		t.Fatalf("neither flag: %+v", n)
	}
}

func TestWorktreeNotes(t *testing.T) {
	got := worktreeNotes(gitwt.Result{Report: gitwt.Report{Blocker: "the repository has submodules", Deps: []string{"node_modules", "web/node_modules"}}})
	want := []string{
		"checked out by git, not cloned: the repository has submodules",
		"with node_modules, web/node_modules (cloned from this checkout; no disk used until a file changes)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := worktreeNotes(gitwt.Result{}); got != nil {
		t.Fatalf("nothing to say: %q", got)
	}
}
