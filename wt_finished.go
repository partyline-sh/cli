package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"partyline.sh/partyline/internal/gitwt"
)

// Worktrees pile up: every session started with --worktree, every agent's review checkout, makes
// one, and nothing removed it when its pull request merged. On one machine that was 116 of them
// and 28 GB. A finished worktree is removed, by `ptln wt prune --yes` and by the watcher.
//
// Finished means all six, so that removing it can lose nothing:
//   - its commit is already on the remote default branch, or (for a detached checkout, which has
//     no branch to merge) on some remote branch;
//   - it has no uncommitted or untracked files;
//   - nothing has been committed, checked out or staged in it for a day;
//   - no terminal pane and no live session is in it;
//   - no brief or batch in the loop backlog is waiting to be built in it;
//   - it holds no ignored settings or key file (.env, a .pem, ...) that exists nowhere else.
//
// The directory goes; the branch stays. The other files git ignores (dependencies, build output)
// go with the directory, which is the point.

// worktreeIdle is how long a worktree must sit untouched before it can be removed. A worktree
// just made from the default branch is "merged" by the first test alone.
const worktreeIdle = 24 * time.Hour

// wtVerdict is one worktree and what the rules say about it.
type wtVerdict struct {
	Path, Branch string
	Remove       bool
	Why          string
}

// finishedWorktrees judges every linked worktree of repo. busy holds the directories in use.
func finishedWorktrees(repo string, now time.Time, busy []string) []wtVerdict {
	return judgeWorktrees(repo, now, busy, "")
}

func judgeWorktrees(repo string, now time.Time, busy []string, onlyPath string) []wtVerdict {
	list, err := gitwt.List(repo)
	if err != nil {
		return nil
	}
	base := gitwt.DefaultRef(repo)
	waiting, backlogErr := backlogCheckouts()
	var out []wtVerdict
	for _, w := range list {
		if onlyPath != "" && onlyPath != w[0] {
			continue
		}
		v := wtVerdict{Path: w[0], Branch: w[1]}
		last := gitwt.LastActivity(v.Path)
		switch {
		case clusterLoopProtected(v.Path):
			v.Why = "the coordinated loop still owns this checkout"
		case worktreeBusy(v.Path, busy):
			v.Why = "a session or terminal is in it"
		case backlogErr != nil:
			v.Why = "the loop backlog cannot be read, so whether work waits for it is not known"
		case waiting[resolvedPath(v.Path)] != "":
			v.Why = "backlog item " + waiting[resolvedPath(v.Path)] + " is waiting to be built in it"
		case gitwt.Dirty(v.Path):
			v.Why = "uncommitted changes"
		case last.IsZero() || now.Sub(last) < worktreeIdle:
			v.Why = "used in the last day"
		case gitwt.HeadWithin(v.Path, base):
			v.Remove, v.Why = true, "merged into "+strings.TrimPrefix(base, "origin/")
		case v.Branch == "" && gitwt.HeadOnRemote(v.Path):
			v.Remove, v.Why = true, "a checkout of a commit that is on the remote"
		default:
			v.Why = "not merged"
		}
		// Last, and only for one about to go: git cannot bring an ignored file back.
		if v.Remove {
			if only := onlyCopy(v.Path, repo); only != "" {
				v.Remove, v.Why = false, "holds "+only+", which is ignored by git and is nowhere else"
			}
		}
		out = append(out, v)
	}
	return out
}

// backlogCheckouts is the checkouts that briefs and batches in the loop backlog will be built in,
// with the item waiting for each. Such a worktree has no commit of its own until its loop starts,
// so it looks merged. An idea does not hold one: its checkout is recorded again with its brief.
func backlogCheckouts() (map[string]string, error) {
	b, err := loadBacklog()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, it := range b.Items {
		if it.Checkout != "" && (it.Kind != backlogIdea || it.Status != "") {
			out[resolvedPath(it.Checkout)] = termSafe(it.ID)
		}
	}
	return out, nil
}

// onlyCopy names a settings or key file in the worktree that git ignores and that has no identical
// copy at the same place in the main tree, or "". Removing the worktree would destroy it: git
// ignores it, so no commit holds it. Partyline seeds a new worktree's .env from the main tree, and
// an untouched copy is safe to lose; one that was edited, or made here, is not.
//
// Dependencies and build output are ignored too and are the point of the cleanup, so only names
// that hold settings or credentials count. A directory ignored whole is searched as well (a
// secrets/ or certs/ folder is the usual home of a key), except the ones package managers and
// build tools fill, whose own sample keys would keep every worktree for ever.
func onlyCopy(worktree, main string) string {
	unique := func(rel string) bool {
		mine, err := os.ReadFile(filepath.Join(worktree, rel))
		if err != nil {
			return true // unreadable: assume it matters
		}
		theirs, err := os.ReadFile(filepath.Join(main, rel))
		return err != nil || string(theirs) != string(mine)
	}
	for _, rel := range gitwt.IgnoredEntries(worktree) {
		if !strings.HasSuffix(rel, "/") {
			if keptByName(filepath.Base(rel)) && unique(rel) {
				return rel
			}
			continue
		}
		if generatedDir(filepath.Base(strings.TrimSuffix(rel, "/"))) {
			continue
		}
		found := ""
		_ = filepath.WalkDir(filepath.Join(worktree, rel), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if generatedDir(d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if inside, relErr := filepath.Rel(worktree, path); relErr == nil && keptByName(d.Name()) && unique(inside) {
				found = inside
				return filepath.SkipAll
			}
			return nil
		})
		if found != "" {
			return found
		}
	}
	return ""
}

// generatedDir: a directory a package manager or a build fills, and can fill again.
func generatedDir(name string) bool {
	switch name {
	case "node_modules", ".venv", "venv", "__pycache__", ".tox", "vendor", "Pods", "DerivedData",
		"target", "dist", "build", "out", ".next", ".expo", ".gradle", ".dart_tool", ".turbo",
		".cache", ".pytest_cache", ".mypy_cache", ".wrangler", "coverage":
		return true
	}
	return false
}

// keptByName: a file whose name says it holds settings or credentials for this checkout.
func keptByName(name string) bool {
	lower := strings.ToLower(name)
	for _, sample := range []string{".example", ".sample", ".template", ".dist"} {
		if strings.HasSuffix(lower, sample) {
			return false
		}
	}
	if lower == ".env" || strings.HasPrefix(lower, ".env.") || lower == ".dev.vars" || lower == ".envrc" {
		return true
	}
	switch filepath.Ext(lower) {
	case ".pem", ".key", ".p8", ".p12", ".keystore", ".jks", ".mobileprovision":
		return true
	}
	return strings.HasPrefix(lower, "credentials") || strings.HasPrefix(lower, "secrets.")
}

// worktreeBusy: one of the busy directories is the worktree or inside it.
func worktreeBusy(path string, busy []string) bool {
	path = resolvedPath(path)
	for _, b := range busy {
		if b = resolvedPath(b); b == path || strings.HasPrefix(b, path+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// resolvedPath follows links, so /tmp and /private/tmp name the same worktree.
func resolvedPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// busyDirectories is where people and agents are working now: every pane of partyline's tmux
// server, and every live session's directory.
func busyDirectories(sessions []aiSession) []string {
	var dirs []string
	if out, err := tmuxCmd("list-panes", "-a", "-F", "#{pane_current_path}").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") { // a line each: a path may hold a space
			if line = strings.TrimSpace(line); line != "" {
				dirs = append(dirs, line)
			}
		}
	}
	for _, s := range sessions {
		if s.Live && s.Cwd != "" {
			dirs = append(dirs, s.Cwd)
		}
	}
	return dirs
}

// knownRepositories are the main working trees partyline has seen work in: the repositories of
// its sessions and of its loops.
func knownRepositories(sessions []aiSession, runs []*loopRun) []string {
	seen := map[string]bool{}
	asked := map[string]bool{}
	add := func(dir string) {
		if dir == "" || asked[dir] {
			return
		}
		asked[dir] = true
		if _, err := os.Stat(dir); err != nil {
			return
		}
		if root := gitwt.MainRoot(dir); root != "" {
			seen[root] = true
		}
	}
	for _, s := range sessions {
		add(s.Cwd)
	}
	for _, r := range runs {
		add(r.Repo)
	}
	repos := make([]string, 0, len(seen))
	for r := range seen {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	return repos
}

// keepWorktreesEnv turns the watcher's removal off. `ptln wt prune` still lists and removes.
const keepWorktreesEnv = "PARTYLINE_KEEP_WORKTREES"

// sweepWorktrees removes the finished worktrees of every repository partyline knows, and records
// each removal.
func sweepWorktrees(now time.Time) {
	lock, ok := claimSweep("sweepWorktrees")
	if !ok {
		return
	}
	defer lock.Close()
	if strings.TrimSpace(os.Getenv("PARTYLINE_KEEP_WORKTREES")) != "" {
		return
	}
	sessions := collectSessions()
	runs := loopRuns()
	busy := protectedDirs(sessions, runs)
	report := storageHealth{Last: controlTime(now)}
	defer func() { _ = writeJobsJSON(sweepReportPath(), report) }()
	for _, repo := range knownRepositories(sessions, runs) {
		for _, v := range finishedWorktrees(repo, now, busy) {
			if !v.Remove {
				report.Kept++
				continue
			}
			if err := checkedWorktreeRemove(repo, v.Path, now); err == nil {
				report.Removed++
				worktreeLog(now, v)
			} else {
				report.Failed++
			}
		}
	}
}

// worktreeLog appends one removal to ~/.partyline/worktree-cleanup.log: what went, and why it
// was safe, for the day someone looks for a directory that is no longer there.
func worktreeLog(now time.Time, v wtVerdict) {
	f, err := os.OpenFile(filepath.Join(stateDir(), "worktree-cleanup.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	branch := v.Branch
	if branch == "" {
		branch = "(detached)"
	}
	fmt.Fprintf(f, "%s removed %s branch %s: %s\n", now.Format(time.RFC3339), v.Path, branch, v.Why)
}

// worktreeSweeper is the watcher's hourly pass. One at a time, off the tick: it runs git in every
// worktree of every repository.
func worktreeSweeper() func() {
	busy := make(chan struct{}, 1)
	last := time.Now() // the first pass is an hour after the watcher starts, not the moment it does
	return func() {
		if time.Since(last) < time.Hour {
			return
		}
		select {
		case busy <- struct{}{}:
			last = time.Now()
			go func() { defer func() { <-busy }(); sweepWorktrees(time.Now()) }()
		default:
		}
	}
}

func checkedWorktreeRemove(repo, path string, now time.Time) error {
	for _, v := range judgeWorktrees(repo, now, protectedDirs(collectSessions(), loopRuns()), path) {
		if v.Path == path && v.Remove {
			return gitwt.Remove(repo, path)
		}
	}
	return fmt.Errorf("worktree no longer eligible for cleanup")
}
func protectedDirs(sessions []aiSession, runs []*loopRun) []string {
	dirs := busyDirectories(sessions)
	for _, r := range runs {
		if r.live() {
			dirs = append(dirs, r.Repo)
		}
	}
	return dirs
}
