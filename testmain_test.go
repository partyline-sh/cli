package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// testScratchHome is the HOME this test process made for itself in init (loop_testhooks_test.go).
// It is empty in a helper process, which uses the home it inherited and removes nothing.
var testScratchHome string

// testHomeOwnerEnv marks the environment of a test process that already made a scratch home.
const testHomeOwnerEnv = "PTLN_TEST_HOME_OWNER"

// TestMain removes the scratch home when the run ends. Nothing did: every `go test` of this
// package, and every helper process a test started from the test binary, left its folder in the
// temp directory. On one machine that was 871 folders and 24 GB in a day.
func TestMain(m *testing.M) {
	code := m.Run()
	removeScratchHome(testScratchHome)
	os.Exit(code)
}

// removeScratchHome deletes dir and everything in it. Go marks module-cache folders read-only,
// and os.RemoveAll cannot empty a folder it may not write to, so they are made writable first.
// It refuses anything that is not a scratch home this package named.
func removeScratchHome(dir string) {
	if dir == "" || filepath.Base(dir) == dir || !isScratchHomeName(filepath.Base(dir)) {
		return
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

func isScratchHomeName(name string) bool {
	const prefix = "ptln-test-home-"
	return len(name) > len(prefix) && name[:len(prefix)] == prefix
}

func TestRemoveScratchHomeDeletesReadOnlyFolders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ptln-test-home-123")
	locked := filepath.Join(dir, "go", "pkg", "mod", "example.com@v1")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "a.go"), []byte("package a"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	removeScratchHome(dir)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("scratch home still there: %v", err)
	}
}

// A wrong path must never be deleted: this runs with whatever the variable holds.
func TestRemoveScratchHomeRefusesOtherFolders(t *testing.T) {
	keep := filepath.Join(t.TempDir(), "not-a-scratch-home")
	if err := os.MkdirAll(keep, 0o755); err != nil {
		t.Fatal(err)
	}
	removeScratchHome(keep)
	removeScratchHome("")
	removeScratchHome("ptln-test-home-relative")
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("removed a folder that is not a scratch home: %v", err)
	}
}
