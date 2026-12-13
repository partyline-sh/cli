package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A first check replaces .git with a symlink to a host directory; the second check must not be
// started with that directory mounted. Needs Docker and a present image (PTLN_TEST_CHECK_IMAGE).
func TestReviewContainerRoundCannotAddGitSymlinkBetweenChecks(t *testing.T) {
	image := os.Getenv("PTLN_TEST_CHECK_IMAGE")
	if image == "" {
		t.Skip("set PTLN_TEST_CHECK_IMAGE to a present image to run the Docker integration test")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	if sock := os.Getenv("PTLN_TEST_DOCKER_HOST"); sock != "" {
		t.Setenv("DOCKER_HOST", sock)
	}
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "sentinel"), []byte("outside-fixture-1611"), 0600); err != nil {
		t.Fatal(err)
	}
	commands := []string{fmt.Sprintf("ln -s %q .git", outside), "cat .git/sentinel"}
	got := runContainerChecks(root, image, "", commands, filepath.Join(t.TempDir(), "log"))
	if len(got.Checks) != 2 {
		t.Fatalf("checks: %+v", got)
	}
	// Preconditions: the first check really ran and really created the symlink, so the test
	// exercises the bypass rather than passing because Docker or the image was unavailable.
	if got.Checks[0].Exit != 0 || got.Checks[0].Infra {
		t.Fatalf("first check did not run: %+v", got.Checks[0])
	}
	if info, err := os.Lstat(filepath.Join(root, ".git")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("first check did not create the .git symlink: %v", err)
	}
	if strings.Contains(got.Checks[1].Tail, "outside-fixture-1611") {
		t.Fatal("second check read the outside fixture via a .git symlink created by the first check")
	}
	if !got.Checks[1].Infra || !strings.Contains(got.Checks[1].Tail, ".git") {
		t.Fatalf("second check was not refused before mounting: %+v", got.Checks[1])
	}
}
