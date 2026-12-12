package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// standInGit puts script first on PATH as `git`. %GIT% in it is the real git.
func standInGit(t *testing.T, script string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+strings.ReplaceAll(script, "%GIT%", real)+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// listedRepo is a repository declared in the boundaries file only (no marker), with a linked
// worktree somewhere else: membership of the worktree rests on what git says.
func listedRepo(t *testing.T) (root, tree string) {
	t.Helper()
	repo, _ := loopRepo(t)
	root = resolveDir(repo)
	tree = filepath.Join(resolveDir(t.TempDir()), "tree")
	gitT(t, root, "worktree", "add", "-q", "-b", "side", tree)
	declareBoundaries(t, boundary{Path: root, Engines: []string{"opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	return root, tree
}

// While a boundary is declared, a repository git cannot be asked about has unknown membership,
// and a launch there is refused with the reason. What git prints on stderr, and what the
// environment tells it, change nothing.
func TestBoundaryGitThatCannotBeAskedRefuses(t *testing.T) {
	launch := func(dir string) error {
		return boundaryAllowsLaunch(&Spec{Label: "claude · work", Argv: []string{"claude"}, Dir: dir})
	}
	unknown := func(tree, why string) string {
		return "git could not be asked which repository " + tree + " belongs to (" + why + "), so whether " + tree + " is in a boundary is unknown. `ptln boundary check " + tree + "` asks again"
	}
	t.Run("git fails", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		_, tree := listedRepo(t)
		plain := t.TempDir()
		standInGit(t, `echo "fatal: detected dubious ownership in repository" >&2; exit 128`)
		want := unknown(tree, "exit status 128: fatal: detected dubious ownership in repository")
		if b, err := boundaryFor(tree); b != nil || err == nil || err.Error() != want {
			t.Fatalf("boundaryFor:\n got %v\nwant %s", err, want)
		}
		if err := launch(tree); err == nil || err.Error() != `not starting "claude · work": `+want {
			t.Fatalf("launch: %v", err)
		}
		// A folder with no repository above it needs no git to be outside.
		if b, err := boundaryFor(plain); b != nil || err != nil {
			t.Fatalf("a plain folder: %+v, %v", b, err)
		}
	})
	t.Run("git prints on stderr and still answers", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		root, tree := listedRepo(t)
		standInGit(t, `echo "warning: something git wanted to say" >&2; exec %GIT% "$@"`)
		if b, err := boundaryFor(tree); err != nil || b == nil || b.Path != root {
			t.Fatalf("boundaryFor: %+v, %v", b, err)
		}
		if err := launch(tree); err == nil || !strings.Contains(err.Error(), "allows only the engine opencode") {
			t.Fatalf("launch: %v", err)
		}
	})
	t.Run("the environment points git elsewhere and makes it trace", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		root, tree := listedRepo(t)
		t.Setenv("GIT_TRACE", "1")
		t.Setenv("GIT_TRACE_SETUP", "1")
		t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "nowhere"))
		t.Setenv("GIT_WORK_TREE", t.TempDir())
		if b, err := boundaryFor(tree); err != nil || b == nil || b.Path != root {
			t.Fatalf("boundaryFor: %+v, %v", b, err)
		}
	})
	t.Run("git answers with more than one path", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		_, tree := listedRepo(t)
		standInGit(t, `echo /somewhere; echo /else`)
		if _, err := boundaryFor(tree); err == nil || err.Error() != unknown(tree, `git answered "/somewhere /else", which is not one absolute path`) {
			t.Fatalf("boundaryFor: %v", err)
		}
	})
	t.Run("git hangs", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		_, tree := listedRepo(t)
		standInGit(t, `exec sleep 20`)
		old := boundaryGitTimeout
		boundaryGitTimeout = 300 * time.Millisecond
		defer func() { boundaryGitTimeout = old }()
		start := time.Now()
		if err := launch(tree); err == nil || err.Error() != `not starting "claude · work": `+unknown(tree, "git did not answer within 300ms") {
			t.Fatalf("launch: %v", err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Fatalf("a hung git held the launch for %s", took)
		}
	})
	t.Run("git is not installed", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		_, tree := listedRepo(t)
		t.Setenv("PATH", t.TempDir())
		if _, err := boundaryFor(tree); err == nil || !strings.Contains(err.Error(), "git could not be asked which repository "+tree+" belongs to (") || !strings.Contains(err.Error(), "executable file not found") {
			t.Fatalf("boundaryFor: %v", err)
		}
	})
	t.Run("the marker needs no git", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		root, _, _ := markedRepo(t)
		tree := filepath.Join(resolveDir(t.TempDir()), "tree")
		gitT(t, root, "worktree", "add", "-q", "-b", "side", tree)
		standInGit(t, `exit 1`)
		if b, err := boundaryFor(tree); err != nil || b == nil || b.Path != root {
			t.Fatalf("boundaryFor: %+v, %v", b, err)
		}
	})
	t.Run("nothing declared: git is not run at all", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		repo, _ := loopRepo(t)
		ran := filepath.Join(t.TempDir(), "ran")
		standInGit(t, `touch '`+ran+`'; exit 1`)
		if b, err := boundaryFor(repo); b != nil || err != nil {
			t.Fatalf("boundaryFor: %+v, %v", b, err)
		}
		if err := launch(repo); err != nil {
			t.Fatalf("launch: %v", err)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Fatal("git was run with no boundary declared")
		}
	})
}

// A directory is inside when any directory above it is: a repository made inside a worktree, a
// worktree whose .git file was deleted, and the same for a repository that carries the marker.
func TestBoundaryCoversWhatIsNestedInAWorktree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, tree := listedRepo(t)
	nested := filepath.Join(tree, "vendor", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, nested, "init", "-q")
	worktree := "it is in a worktree of that repository (git common directory " + filepath.Join(root, ".git") + ")"
	for _, dir := range []string{nested, filepath.Join(nested, "deeper", "gone")} {
		if b, why, err := boundaryMatch(dir); err != nil || b == nil || b.Path != root || why != worktree {
			t.Fatalf("%s: %+v, %q, %v", dir, b, why, err)
		}
	}
	if err := boundaryAllowsLaunch(&Spec{Argv: []string{"claude"}, Dir: nested}); err == nil {
		t.Fatal("claude started in a repository nested in the boundary's worktree")
	}
	// The worktree's own link to the repository is deleted: git still has it registered.
	if err := os.Remove(filepath.Join(tree, ".git")); err != nil {
		t.Fatal(err)
	}
	b, why, err := boundaryMatch(filepath.Join(tree, "memory"))
	if err != nil || b == nil || b.Path != root || why != "it is inside "+tree+", which is a working folder git has registered for that repository" {
		t.Fatalf("a worktree with no .git: %+v, %q, %v", b, why, err)
	}
	if b, _, err := boundaryMatch(nested); err != nil || b == nil {
		t.Fatalf("the nested repository after that: %+v, %v", b, err)
	}

	// The same nesting under a repository that carries the marker, with the files gone.
	marked, _, _ := markedRepo(t)
	inner := filepath.Join(marked, "vendor", "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, inner, "init", "-q")
	if b, _ := boundaryFor(inner); b == nil || b.Path != marked {
		t.Fatalf("a repository nested in a marked one: %+v", b)
	}
}

// A directory boundary is the directory on disk, however its path is spelled.
func TestBoundaryPathSpelledInAnotherCase(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(resolveDir(t.TempDir()), "PlainDir")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(dir), "plaindir")
	if !sameOnDisk(dir, other) {
		t.Skip("this file system tells PlainDir from plaindir, so there is no second spelling")
	}
	if _, errText := runBoundary("", "add", dir, "--engines", "opencode"); errText != "" {
		t.Fatal(errText)
	}
	for _, spelled := range []string{other, filepath.Join(other, "sub"), filepath.Join(filepath.Dir(dir), "PLAINDIR", "SUB")} {
		if b, err := boundaryFor(spelled); err != nil || b == nil || b.Path != dir {
			t.Fatalf("%s: %+v, %v", spelled, b, err)
		}
		if err := boundaryAllowsLaunch(&Spec{Argv: []string{"claude"}, Dir: spelled}); err == nil {
			t.Fatalf("claude started in %s", spelled)
		}
	}
}

// A snapshot stays inside its repository's boundary when its scratch record is gone: reviewers
// are asked about the repository itself, and a temporary folder of partyline's with no record
// is not taken to be outside.
func TestBoundarySnapshotWithNoScratchRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ran := standInEngines(t)
	repo := boundaryRepo(t)
	root := resolveDir(repo)
	snap, err := takeSnapshot(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Cleanup()
	records, _ := filepath.Glob(filepath.Join(scratchRecords(), "*.json"))
	if len(records) == 0 {
		t.Fatal("the snapshot made no record")
	}
	for _, r := range records {
		_ = os.Remove(r)
	}
	dir := resolveDir(snap.Dir)
	noRecord := dir + " is one of partyline's temporary folders, and the record of the repository it was made from (in " + scratchRecords() + ") is missing or cannot be read, so whether it is in a boundary is unknown"
	if b, err := boundaryFor(snap.Dir); b != nil || err == nil || err.Error() != noRecord {
		t.Fatalf("boundaryFor:\n got %v\nwant %s", err, noRecord)
	}
	claude := loopEngine{Name: "claude"}
	// The reviewer paths name the repository, and the boundary is asked about that first.
	inRepo := "not starting the loop's reviewer (claude): loops are not available in a boundary yet, and " + repo + " is in the boundary " + root + ". `ptln boundary check " + repo + "` shows the boundary"
	rv := reviewWith(claude, snap.Dir, "review it", "", false, reviewAt{label: "1", source: snap.Root})
	if rv.Error != inRepo {
		t.Errorf("a round's reviewer:\n got %s\nwant %s", rv.Error, inRepo)
	}
	for _, e := range []loopEngine{claude, {Name: "codex"}} {
		_, _, err = runReviewer(withLaunchSource(t.Context(), repo), e, snap.Dir, "review it")
		if err == nil || !strings.Contains(err.Error(), "loops are not available in a boundary yet, and "+repo+" is in the boundary "+root) {
			t.Errorf("%s with its source named: %v", e.Name, err)
		}
		// With no source named, the folder alone is still not taken to be outside.
		_, _, err = runReviewer(t.Context(), e, snap.Dir, "review it")
		wantErr(t, e.Name+" with no source named", err, "not starting the loop's reviewer ("+e.Name+"): "+noRecord)
	}
	if got := ran(); len(got) != 0 {
		t.Fatalf("engines were started: %v", got)
	}
	// With nothing declared, the same folder is nobody's business.
	if _, errText := runBoundary("", "rm", repo); errText != "" {
		t.Fatal(errText)
	}
	if b, err := boundaryFor(snap.Dir); b != nil || err != nil {
		t.Fatalf("with nothing declared: %+v, %v", b, err)
	}
}
