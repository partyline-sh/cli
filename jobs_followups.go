package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// RegisterRepo adds the repository containing dir to the jobs registry when it has a
// .partyline/jobs.yaml, so jobs that arrived through git are listed, scheduled and shown in the UI
// without `ptln jobs add`. It never approves anything. The home directory and partyline's own
// state (where run worktrees live) are never registered. It reports whether the repo was added.
func (a *localJobsActions) RegisterRepo(dir string) (bool, error) {
	root, err := jobsRepoRoot(dir)
	if err != nil {
		return false, nil // not a repository: nothing to register
	}
	if _, err := os.Stat(jobsYAMLPath(root)); err != nil {
		return false, nil
	}
	home := filepath.Dir(filepath.Dir(a.dir)) // a.dir is <home>/.partyline/jobs
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	if root == "/" || root == home || insideCheckPath(root, filepath.Join(home, ".partyline")) {
		return false, nil
	}
	added := false
	err = withJobsFileLock(filepath.Join(a.dir, "service.lock"), func() error {
		var repos []string
		registry := filepath.Join(a.dir, "repos.json")
		if err := readJobsJSON(registry, &repos); err != nil {
			return err
		}
		for _, r := range repos {
			if r == root {
				return nil
			}
		}
		repos = append(repos, root)
		sort.Strings(repos)
		added = true
		return writeJobsJSON(registry, repos)
	})
	return added, err
}

// jobsRunPtlnBin makes <run dir>/bin/ptln a link to this process's own executable (the supervisor,
// which is the runner's ptln build) and returns the bin directory for the agent's PATH.
func jobsRunPtlnBin(runDir string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	bin := filepath.Join(runDir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return "", err
	}
	link := filepath.Join(bin, "ptln")
	_ = os.Remove(link)
	return bin, os.Symlink(exe, link)
}

// jobsRegisterHere registers the repo containing dir. A failure is reported on errw in one line and
// never stops the command that triggered it.
func jobsRegisterHere(a jobsActions, dir string, errw io.Writer) {
	if _, err := a.RegisterRepo(dir); err != nil {
		fmt.Fprintln(errw, "ptln jobs: could not register this repository: "+jobsText(err.Error()))
	}
}
