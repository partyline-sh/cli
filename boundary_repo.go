package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// How a boundary finds a repository, and how a repository carries its boundary.
//
// The marker: `ptln boundary add` writes the boundary's id into the repository's git COMMON
// directory, <common-dir>/partyline-boundary. It is not in the working tree, is never tracked,
// and travels with the repository when it is moved or renamed; only `ptln boundary rm` removes
// it. It is found by reading the file system, so it is seen with no boundaries file at all and
// with no working git.
//
// git itself is asked for a common directory only while a boundary is declared, and only where
// the file system shows a repository. An answer that is not exactly one absolute path, a failure
// or a timeout means membership is UNKNOWN there, and the caller refuses.

const boundaryMarkerName = "partyline-boundary"

var boundaryID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func newBoundaryID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// repoCommonDirFS is the git common directory of the repository whose top is dir, read from the
// file system: dir/.git as a directory, dir/.git as a worktree's or submodule's pointer file, or
// dir itself when it is a bare repository. "" when dir is the top of no repository.
func repoCommonDirFS(dir string) string {
	gitdir := filepath.Join(dir, ".git")
	info, err := os.Stat(gitdir)
	switch {
	case err == nil && !info.IsDir():
		b, err := os.ReadFile(gitdir)
		rest, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
		if err != nil || !ok || strings.TrimSpace(rest) == "" {
			return gitdir // a .git that cannot be read as a pointer: a repository git must explain
		}
		if gitdir = strings.TrimSpace(rest); !filepath.IsAbs(gitdir) {
			gitdir = filepath.Join(dir, gitdir)
		}
	case err != nil:
		if !isFile(filepath.Join(dir, "HEAD")) || !isDir(filepath.Join(dir, "objects")) {
			return ""
		}
		gitdir = dir // a bare repository
	}
	if b, err := os.ReadFile(filepath.Join(gitdir, "commondir")); err == nil {
		if common := strings.TrimSpace(string(b)); filepath.IsAbs(common) {
			return filepath.Clean(common)
		} else if common != "" {
			return filepath.Join(gitdir, common)
		}
	}
	return filepath.Clean(gitdir)
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
func isDir(path string) bool { info, err := os.Stat(path); return err == nil && info.IsDir() }

// boundaryGitTimeout is how long git may take to say where a repository's common directory is.
var boundaryGitTimeout = 2 * time.Second

// gitCommonDir asks git for the common directory of the repository at dir. Only what git prints
// on its standard output counts, and it must be one absolute path. The environment is cleaned of
// everything that points git somewhere else or makes it print more (GIT_DIR, GIT_WORK_TREE,
// GIT_TRACE and the rest); where its configuration is read from is kept.
func gitCommonDir(dir string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), boundaryGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.WaitDelay = 200 * time.Millisecond
	cmd.Env = []string{"LC_ALL=C"}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		keep := name == "GIT_CONFIG_GLOBAL" || name == "GIT_CONFIG_SYSTEM" || name == "GIT_CONFIG_NOSYSTEM"
		if (!strings.HasPrefix(name, "GIT_") || keep) && name != "LC_ALL" {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	said := strings.TrimSpace(stderr.String())
	if i := strings.IndexByte(said, '\n'); i >= 0 {
		said = said[:i]
	}
	switch {
	case ctx.Err() != nil:
		return "", fmt.Errorf("git did not answer within %s", boundaryGitTimeout)
	case err != nil && said != "":
		return "", fmt.Errorf("%v: %s", err, said)
	case err != nil:
		return "", err
	}
	answer := strings.TrimRight(string(out), "\r\n")
	if !filepath.IsAbs(answer) || strings.ContainsAny(answer, "\r\n") {
		return "", fmt.Errorf("git answered %q, which is not one absolute path", clipVis(strings.Join(strings.Fields(string(out)), " "), 80))
	}
	if real, err := filepath.EvalSymlinks(answer); err == nil {
		answer = real
	}
	return answer, nil
}

// readBoundaryMarker is the id in common's marker. present: there is a marker, whatever it holds.
func readBoundaryMarker(common string) (id string, present bool) {
	b, err := os.ReadFile(filepath.Join(common, boundaryMarkerName))
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if id = strings.TrimSpace(string(b)); err != nil || !boundaryID.MatchString(id) {
		return "", true // a marker nobody can read still says: this repository is in a boundary
	}
	return id, true
}

func writeBoundaryMarker(common, id string) error {
	return relayPrivateFile(filepath.Join(common, boundaryMarkerName), []byte(id+"\n"))
}

func removeBoundaryMarker(common string) error {
	if err := os.Remove(filepath.Join(common, boundaryMarkerName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// registeredWorktrees are the working folders git has recorded for the repository at common
// (<common>/worktrees/<name>/gitdir names each one's .git file). A worktree whose .git file was
// deleted has lost its own link to the repository; this record still names it.
func registeredWorktrees(common string) []string {
	entries, _ := os.ReadDir(filepath.Join(common, "worktrees"))
	var tops []string
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(common, "worktrees", e.Name(), "gitdir"))
		p := strings.TrimSpace(string(b))
		if err != nil || p == "" {
			continue
		}
		if !filepath.IsAbs(p) { // git worktree add --relative-paths
			p = filepath.Join(common, "worktrees", e.Name(), p)
		}
		tops = append(tops, filepath.Dir(p))
	}
	return tops
}
