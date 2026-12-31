package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// markedRepo is a repository declared with `ptln boundary add`, so it carries the marker. It
// returns the repository's resolved path, its marker file and the boundary's id.
func markedRepo(t *testing.T) (root, marker, id string) {
	t.Helper()
	repo, _ := loopRepo(t)
	root = resolveDir(repo)
	if _, err := runBoundary("", "add", repo, "--engines", "opencode", "--models", "acme/secure-*", "--default-model", "acme/secure-large"); err != "" {
		t.Fatal(err)
	}
	marker = filepath.Join(root, ".git", "partyline-boundary")
	return root, marker, strings.TrimSpace(mustRead(t, marker))
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

// The marker is the boundary's id in the repository's git common directory: private, outside
// the working tree, never seen by git status, and removed only by `ptln boundary rm`.
func TestBoundaryMarkerIsWrittenIntoTheCommonDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, marker, id := markedRepo(t)
	info, err := os.Stat(marker)
	if err != nil || info.Mode().Perm() != 0o600 || !boundaryID.MatchString(id) || mustRead(t, marker) != id+"\n" {
		t.Fatalf("marker %s: %v %v %q", marker, info, err, mustRead(t, marker))
	}
	if set := loadBoundaries(); len(set.list) != 1 || set.list[0].ID != id || set.list[0].Path != root {
		t.Fatalf("the file does not carry the marker's id: %+v", set.list)
	}
	if status := gitT(t, root, "status", "--porcelain", "--ignored"); status != "" {
		t.Fatalf("git sees the marker: %q", status)
	}
	// From a linked worktree the marker is found in the same common directory.
	tree := filepath.Join(t.TempDir(), "tree")
	gitT(t, root, "worktree", "add", "-q", "-b", "side", tree)
	b, why, err := boundaryMatch(tree)
	if err != nil || b == nil || b.Path != root || why != "it carries that boundary's marker ("+marker+")" {
		t.Fatalf("a worktree: %+v, %q, %v", b, why, err)
	}
	out, errText := runBoundary("", "rm", tree)
	wantOutput(t, "rm from a worktree", out, errText, "boundary removed: "+root+" (0 left)\n", "")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("rm left the marker: %v", err)
	}
	if b, err := boundaryFor(tree); b != nil || err != nil {
		t.Fatalf("after rm: %+v, %v", b, err)
	}
}

// A repository keeps its boundary when the files that declare it are deleted, emptied or
// replaced: with the marker and no policy, every launch there is refused, and the message says
// which repository carries the marker and the two ways out.
func TestBoundaryMarkerOutlivesTheFiles(t *testing.T) {
	for name, damage := range map[string]func(){
		"both files deleted": func() { _ = os.Remove(boundariesPath()); _ = os.Remove(boundariesListPath()) },
		"file emptied, list empty": func() {
			_ = os.WriteFile(boundariesPath(), []byte(`{"boundaries":[]}`), 0o600)
			_ = os.WriteFile(boundariesListPath(), []byte("[]"), 0o600)
		},
		"file deleted, list empty": func() { _ = os.Remove(boundariesPath()); _ = os.WriteFile(boundariesListPath(), []byte("[]"), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			root, marker, id := markedRepo(t)
			tree := filepath.Join(t.TempDir(), "tree")
			gitT(t, root, "worktree", "add", "-q", "-b", "side", tree)
			damage()
			want := "the repository " + root + " carries a boundary marker (" + marker + "), and no boundary in " + boundariesPath() + " has its id, so what the boundary allows is unknown. Declare it again with `ptln boundary add " + root + "`, or remove the marker with `ptln boundary rm " + root + "`"
			for _, dir := range []string{root, filepath.Join(root, "memory"), tree} {
				if b, err := boundaryFor(dir); b != nil || err == nil || err.Error() != want {
					t.Fatalf("boundaryFor(%s):\n got %v\nwant %s", dir, err, want)
				}
				err := boundaryAllowsLaunch(&Spec{Label: "opencode · work", Argv: []string{"opencode", "-m", "acme/secure-large"}, Dir: dir})
				if err == nil || err.Error() != `not starting "opencode · work": `+want {
					t.Fatalf("launch in %s: %v", dir, err)
				}
			}
			if out, errText := runBoundary("", "check", root); out != "" || errText != want {
				t.Fatalf("check: %q %q", out, errText)
			}
			// add again re-attaches by the marker's id.
			if _, errText := runBoundary("", "add", tree, "--engines", "opencode", "--models", "acme/secure-*", "--default-model", "acme/secure-large"); errText != "" {
				t.Fatal(errText)
			}
			if b, err := boundaryFor(tree); err != nil || b == nil || b.ID != id || b.Path != root || strings.TrimSpace(mustRead(t, marker)) != id {
				t.Fatalf("after add again: %+v, %v", b, err)
			}
			// Or the marker is removed, and with it the boundary.
			damage()
			out, errText := runBoundary("", "rm", filepath.Join(root, "memory"))
			wantOutput(t, "rm of a marker with no policy", out, errText, "boundary marker removed from "+root+" (it had no boundary in "+boundariesPath()+")\n", "")
			if b, err := boundaryFor(tree); b != nil || err != nil {
				t.Fatalf("after rm: %+v, %v", b, err)
			}
		})
	}
	t.Run("file unreadable and the list gone", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		root, marker, _ := markedRepo(t)
		_ = os.WriteFile(boundariesPath(), []byte("{}"), 0o600)
		_ = os.Remove(boundariesListPath())
		_, err := boundaryFor(root)
		if err == nil || !strings.Contains(err.Error(), "cannot be read: line 1: ") || !strings.Contains(err.Error(), "and the repository "+root+" carries a boundary marker ("+marker+")") {
			t.Fatalf("boundaryFor: %v", err)
		}
	})
}

// A repository that is moved or renamed takes its boundary with it: the marker's id finds the
// policy, and the boundary's path follows. What is left at, or later put at, the old path is
// not a boundary, and neither is the folder above a boundary whose path is gone.
func TestBoundaryFollowsAMovedRepository(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, _, id := markedRepo(t)
	moved := filepath.Join(resolveDir(t.TempDir()), "renamed")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	out, _ := runBoundary("", "ls")
	if !strings.Contains(out, "  missing        "+root+" is no longer there.") {
		t.Fatalf("ls before anything asks from the new place:\n%s", out)
	}
	b, err := boundaryFor(filepath.Join(moved, "memory"))
	if err != nil || b == nil || b.ID != id || b.Path != moved || !b.allowsEngine("opencode") {
		t.Fatalf("at the new path: %+v, %v", b, err)
	}
	out, errText := runBoundary("", "ls")
	wantOutput(t, "ls after the move", out, errText, moved+"  ("+filepath.Base(root)+")\n  engines        opencode\n  models         acme/secure-*\n  default model  acme/secure-large\n  mcp servers    none besides Partyline's own (partyline)\n  status         ok\n", "")
	// Recording the new path keeps the older form an older ptln reads (boundary_shape.go).
	if written := mustRead(t, boundariesPath()); strings.Contains(written, `"folders"`) || !strings.Contains(written, `"path": "`+moved+`"`) {
		t.Fatalf("the file after the move:\n%s", written)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if b, err := boundaryFor(root); b != nil || err != nil {
		t.Fatalf("a new folder at the old path: %+v, %v", b, err)
	}

	// A copy carries the marker too: it is inside the same boundary, and the path stays put.
	copyDir := filepath.Join(resolveDir(t.TempDir()), "copy")
	if out, err := exec.Command("cp", "-R", moved, copyDir).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
	if b, err := boundaryFor(copyDir); err != nil || b == nil || b.Path != moved {
		t.Fatalf("a copy: %+v, %v", b, err)
	}
	if set := loadBoundaries(); len(set.list) != 1 || set.list[0].Path != moved {
		t.Fatalf("the copy took the boundary's path: %+v", set.list)
	}
}

func TestBoundaryWhosePathIsGoneDoesNotClaimWhatIsAboveIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	outer, _ := loopRepo(t)
	outer = resolveDir(outer)
	inner := filepath.Join(outer, "vendor", "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	gitT(t, inner, "init", "-q")
	declareBoundaries(t, boundary{Path: inner, Engines: []string{"opencode"}, Models: []string{"*"}})
	if b, _ := boundaryFor(inner); b == nil {
		t.Fatal("the nested repository is not in its own boundary")
	}
	if b, err := boundaryFor(outer); b != nil || err != nil {
		t.Fatalf("the repository around it: %+v, %v", b, err)
	}
	if err := os.RemoveAll(inner); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{outer, filepath.Join(outer, "vendor")} {
		if b, err := boundaryFor(dir); b != nil || err != nil {
			t.Fatalf("%s after the boundary's path was deleted: %+v, %v", dir, b, err)
		}
	}
	if b, _ := boundaryFor(inner); b == nil {
		t.Fatal("the deleted path itself is no longer the boundary")
	}
	out, errText := runBoundary("", "ls")
	if errText != "" || !strings.Contains(out, "  missing        "+inner+" is no longer there.") {
		t.Fatalf("ls: %q %q", out, errText)
	}
	if out, errText := runBoundary("", "rm", inner); errText != "" || out != "boundary removed: "+inner+" (0 left)\n" {
		t.Fatalf("rm of a boundary whose path is gone: %q %q", out, errText)
	}
}
