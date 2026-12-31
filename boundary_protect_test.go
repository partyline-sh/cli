package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Membership and protection agree for copies: partyline's own copy of a working tree known only
// from the record (its registration pruned, so git no longer names it) is inside the boundary
// and is kept from a session outside, as the working tree itself is.
func TestCopyOfARecordedWorkingTreeIsProtected(t *testing.T) {
	repo, parent, outside := blockFixture(t)
	tree := realDir(t, parent, "secure-pruned")
	b, err := boundaryFor(repo)
	if err != nil || b == nil {
		t.Fatal(b, err)
	}
	boundaryRemember(b, tree)
	copyDir := realDir(t, t.TempDir(), "ptln-copy")
	if err := saveScratch("precorded", scratchRecord{Path: copyDir, Source: filepath.Join(tree, "sub")}); err != nil {
		t.Fatal(err)
	}
	// Protection is asked first: nothing has yet asked whether the copy is a member (which
	// would add it to the record).
	paths, err := protectedPaths()
	if err != nil || !slices.Contains(paths, copyDir) || !slices.Contains(paths, tree) {
		t.Fatalf("a member copy is not protected: %q %v", paths, err)
	}
	if got, _, err := withReadBlock(Spec{Dir: outside}, []string{"claude"}); err != nil || !strings.Contains(strings.Join(got, " "), "Read(/"+copyDir+"/**)") {
		t.Fatalf("the claude block leaves the copy out: %q %v", got, err)
	}
	if b, err := boundaryFor(copyDir); err != nil || b == nil {
		t.Fatalf("the copy is not a member: %v %v", b, err)
	}
}

// Claude's transcripts of the sessions that worked in a boundary are kept from a session
// outside, under the person's home and under each adopted home: the tree's folder and those of
// folders inside it. Another project's transcripts are not.
func TestClaudeTranscriptsOfABoundaryAreProtected(t *testing.T) {
	repo, _, outside := blockFixture(t)
	claudeHome := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	adopted := t.TempDir()
	if err := os.MkdirAll(daemonDir(), 0o700); err != nil || os.WriteFile(filepath.Join(daemonDir(), rootsFile), []byte(`[{"home":"`+adopted+`"}]`), 0o600) != nil {
		t.Fatal(err)
	}
	enc := claudeProjectDir(repo)
	want := []string{
		filepath.Join(claudeHome, "projects", enc),
		filepath.Join(claudeHome, "projects", enc+"-src"),
		filepath.Join(adopted, ".claude", "projects", enc),
	}
	other := filepath.Join(claudeHome, "projects", claudeProjectDir(outside))
	for _, d := range append(slices.Clone(want), other) {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for i := range want {
		want[i] = resolveDir(want[i])
	}
	paths, err := protectedPaths()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !slices.Contains(paths, w) {
			t.Errorf("transcripts %s are not kept from a session outside: %q", w, paths)
		}
	}
	if slices.Contains(paths, resolveDir(other)) {
		t.Errorf("another project's transcripts are kept: %q", paths)
	}
	// As claude outside gets it.
	got, _, err := withReadBlock(Spec{Dir: outside}, []string{"claude"})
	if err != nil || !strings.Contains(strings.Join(got, " "), "Read(/"+want[0]+"/**)") {
		t.Fatalf("the claude block leaves the transcripts out: %q %v", got, err)
	}
}
