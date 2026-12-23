// Package gitwt creates and removes git worktrees for isolated agent sessions (E3).
//
// Mechanics follow the battle-tested shape of agent-deck's internal/git (MIT): branch
// resolution (existing local → reuse; on origin → track; new → rooted at a FRESH
// origin/<default> so parallel agents don't fork from a stale local HEAD), and — the
// part that actually matters — teardown that interrogates git before deleting anything,
// so a bug can never rm -rf the user's real repository.
package gitwt

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// gitCmd builds a git command against a repo/dir (prompts disabled, so nothing hangs
// waiting for credentials).
func gitCmd(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	return cmd
}

// git runs a git command and returns trimmed combined output.
func git(dir string, args ...string) (string, error) {
	out, err := gitCmd(dir, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// RepoRoot resolves the repository work-tree root containing dir ("" → not a repo).
func RepoRoot(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not a git repository: %s", dir)
	}
	return out, nil
}

var slugRe = regexp.MustCompile(`[^a-zA-Z0-9._/-]+`)

// Slug sanitizes a name into a git-legal branch component: illegal runs collapse to '-',
// no leading/trailing separators, no ".." or ".lock".
func Slug(name string) string {
	s := slugRe.ReplaceAllString(strings.TrimSpace(name), "-")
	s = strings.Trim(s, "-/.")
	s = strings.ReplaceAll(s, "..", "-")
	s = strings.TrimSuffix(s, ".lock")
	return s
}

// FlatSlug is Slug with '/' collapsed to '-' — a single-segment, D/F-conflict-proof branch name.
// Slug keeps '/' because it's git-legal (a `feat/x` ref), but auto-derived names (a crank task title
// like "Move Epic/Feature/Task…") pick up accidental slashes that then can't coexist with a plain
// `…Move-Epic` branch (git's directory/file ref conflict). Use this whenever the name is generated,
// not author-chosen.
func FlatSlug(name string) string { return strings.ReplaceAll(Slug(name), "/", "-") }

// WorktreeContainer is the single hidden directory that holds ALL of a parent directory's
// worktrees. One dot-dir instead of N loose `repo--branch` siblings: a dev directory with a
// dozen crank tasks in flight stays one `ls` entry, and everything inside is self-evidently
// partyline's to manage.
const WorktreeContainer = ".partyline-worktrees"

// Path returns where a worktree for (repo, branch) lives:
// `<parent>/.partyline-worktrees/<repoName>--<slug>` with '/' in the branch flattened.
// Outside the repo (not a subdirectory) so nothing needs gitignoring and `git status` in the
// main tree stays clean; inside ONE container so the parent directory doesn't sprawl — 20+
// loose `partyline--crank-…` siblings of the repo is what this replaces.
//
// LEGACY FALLBACK: worktrees created before the container existed live as direct siblings
// (`<parent>/<repoName>--<slug>`). If that path exists and the container one doesn't, return
// it — so resume, verify, and removal keep working on in-flight work across the upgrade.
// The legacy path is only ever RETURNED for a dir that already exists; nothing new is created
// there.
func Path(repo, branch string) string {
	name := filepath.Base(repo) + "--" + FlatSlug(branch)
	contained := filepath.Join(filepath.Dir(repo), WorktreeContainer, name)
	if _, err := os.Stat(contained); err == nil {
		return contained
	}
	if legacy := filepath.Join(filepath.Dir(repo), name); dirExists(legacy) {
		return legacy
	}
	return contained
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// defaultBranchRef returns "origin/<default>" after a best-effort refresh, or "" when
// there's no usable remote. New branches root here — a FRESH remote default — instead of
// the caller's possibly-stale local HEAD.
func defaultBranchRef(repo string) string {
	head, err := git(repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil || !strings.HasPrefix(head, "origin/") {
		return ""
	}
	name := strings.TrimPrefix(head, "origin/")
	// Refresh it (best-effort — offline just uses what we have).
	_, _ = git(repo, "fetch", "origin", name)
	return head
}

// Create makes a worktree for `name` next to the repo and returns (path, branch).
//   - existing local branch  → reuse it
//   - branch exists on origin → local tracking branch
//   - otherwise              → new branch off a fresh origin/<default> (fallback: HEAD)
//
// Creating over an existing directory fails (git refuses) — no silent reuse.
func Create(repo, name string) (string, string, error) {
	r, err := CreateWith(repo, name, "", Options{})
	return r.Path, r.Branch, err
}

// CreateFrom is Create with an explicit base commit-ish for a NEW branch — fork semantics:
// the worktree starts exactly where `base` is (e.g. the forking session's HEAD), not at
// origin/<default>. Existing local/origin branches still win over the base.
func CreateFrom(repo, name, base string) (string, string, error) {
	r, err := CreateWith(repo, name, base, Options{})
	return r.Path, r.Branch, err
}

// CreateWith is CreateFrom that also says how the worktree's files got there, and takes what
// else to bring (Options). Where the file system can, the files are cloned from repo's working
// tree instead of checked out (clone.go); the worktree is the same either way.
func CreateWith(repo, name, base string, opts Options) (Result, error) {
	branch := Slug(name)
	if branch == "" {
		return Result{}, fmt.Errorf("worktree needs a usable branch name (got %q)", name)
	}
	path := Path(repo, branch)
	// Ensure the container exists — git's worktree add creates leading directories on most
	// versions, but relying on that across every git users run is how a path bug ships.
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if _, err := os.Stat(path); err == nil {
		// The directory already exists. If it's this branch's linked worktree, reuse it —
		// "launch another agent in the same worktree" is a legitimate ask; anything else is a
		// conflict the user must resolve.
		if IsLinkedWorktree(path) {
			if cur, _ := git(path, "branch", "--show-current"); cur == branch {
				return Result{Path: path, Branch: branch}, nil
			}
		}
		return Result{}, fmt.Errorf("%s already exists and isn't this branch's worktree", path)
	}

	// args is what follows `git worktree add`; target is the commit the worktree will be at.
	var args []string
	target := "HEAD"
	switch {
	case hasLocalBranch(repo, branch):
		args, target = []string{path, branch}, "refs/heads/"+branch
	case hasRemoteBranch(repo, branch):
		args, target = []string{"--track", "-b", branch, path, "origin/" + branch}, "refs/remotes/origin/"+branch
	case base != "":
		args, target = []string{"-b", branch, path, base}, base
	default:
		if def := defaultBranchRef(repo); def != "" {
			args, target = []string{"-b", branch, path, def}, def
		} else {
			args = []string{"-b", branch, path}
		}
	}
	res := Result{Path: path, Branch: branch}
	plan, why := PlanClone(repo, filepath.Dir(path), target)
	res.Blocker = why
	if plan == nil {
		if _, err := git(repo, append([]string{"worktree", "add"}, args...)...); err != nil {
			return Result{}, fmt.Errorf("git worktree add: %w", err)
		}
		// Checked out by git for a reason of the repository's; the ignored folders can still be cloned.
		if opts.Deps && why != "" && CloneAvailable(repo, filepath.Dir(path)) {
			res.Deps = cloneDeps(context.Background(), repo, path)
		}
		return res, nil
	}
	if _, err := git(repo, append([]string{"worktree", "add", "--no-checkout"}, args...)...); err != nil {
		return Result{}, fmt.Errorf("git worktree add: %w", err)
	}
	rep, err := plan.Populate(context.Background(), path, opts)
	if err != nil {
		// A worktree with no files in it is worse than none: the branch stays, as it does
		// when git's own checkout fails.
		_, _ = git(repo, "worktree", "remove", "--force", path)
		return Result{}, err
	}
	res.Report = rep
	return res, nil
}

func hasLocalBranch(repo, branch string) bool {
	_, err := git(repo, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

func hasRemoteBranch(repo, branch string) bool {
	_, err := git(repo, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+branch)
	return err == nil
}

// IsLinkedWorktree reports whether path is a LINKED worktree — never the main working
// tree. It asks git, not path conventions: a linked worktree's git dir lives at
// `<repo>/.git/worktrees/<id>` (parent basename "worktrees"), the main tree's at
// `<repo>/.git`. This is the load-bearing guard for every destructive operation.
func IsLinkedWorktree(path string) bool {
	if out, err := git(path, "rev-parse", "--absolute-git-dir"); err == nil && out != "" {
		return filepath.Base(filepath.Dir(out)) == "worktrees"
	}
	// Orphaned worktree (its admin dir was pruned): .git is a FILE "gitdir: …/worktrees/<id>".
	b, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil {
		return false
	}
	return strings.Contains(string(b), "/worktrees/")
}

// Remove tears a worktree down. Hard gates, all of which must hold:
// the path is a linked worktree (per git, above), and it is not the repo root itself
// (compared via EvalSymlinks so /var vs /private/var can't slip through on macOS).
// After `git worktree remove --force` a stubborn tree (node_modules etc.) falls back to
// os.RemoveAll — allowed ONLY because the linked-worktree gate already passed.
func Remove(repo, path string) error {
	rp, _ := filepath.EvalSymlinks(repo)
	pp, _ := filepath.EvalSymlinks(path)
	if rp == "" || pp == "" || rp == pp {
		return fmt.Errorf("refusing to remove %s: it is the repository itself", path)
	}
	if !IsLinkedWorktree(path) {
		return fmt.Errorf("refusing to remove %s: not a linked git worktree", path)
	}
	if _, err := git(repo, "worktree", "remove", "--force", path); err == nil {
		return nil
	}
	// Force-remove failed (untracked bulk, locked files). The gates above make this safe.
	if err := os.RemoveAll(pp); err != nil {
		return err
	}
	_, _ = git(repo, "worktree", "prune")
	return nil
}

// List returns the repo's linked worktrees as (path, branch) pairs — the main working
// tree is excluded (it's not removable, so callers shouldn't see it as one).
func List(repo string) ([][2]string, error) {
	out, err := git(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var res [][2]string
	var path, branch string
	flush := func() {
		if path != "" && IsLinkedWorktree(path) {
			res = append(res, [2]string{path, branch})
		}
		path, branch = "", ""
	}
	for _, ln := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(ln, "worktree "):
			flush()
			path = strings.TrimPrefix(ln, "worktree ")
		case strings.HasPrefix(ln, "branch refs/heads/"):
			branch = strings.TrimPrefix(ln, "branch refs/heads/")
		}
	}
	flush()
	return res, nil
}

// Dirty reports whether a worktree has uncommitted work — tracked modifications OR untracked files.
//
// The load-bearing guard for automated teardown (#641). A cleanup pass found a crank worktree
// holding 23 uncommitted files; Remove uses `--force` (and falls back to os.RemoveAll), so a reaper
// that did not check first would have destroyed real work with no way back.
//
// FAILS DIRTY. If git cannot be asked — the path is gone, the admin dir was pruned, git errors —
// the honest answer is "I don't know", and the only safe reading of "I don't know" before an
// irreversible delete is "assume there is something here".
func Dirty(path string) bool {
	out, err := git(path, "status", "--porcelain")
	if err != nil {
		return true
	}
	return strings.TrimSpace(out) != ""
}

// DefaultRef is the remote default branch as a ref ("origin/main"), freshly fetched when the
// remote answers, or "" when the repository has no origin/HEAD.
func DefaultRef(repo string) string { return defaultBranchRef(repo) }

// HeadWithin reports whether the commit checked out in path is already part of ref: nothing in
// the worktree's history would be lost with it. False when git cannot say.
func HeadWithin(path, ref string) bool {
	if ref == "" {
		return false
	}
	_, err := git(path, "merge-base", "--is-ancestor", "HEAD", ref)
	return err == nil
}

// HeadOnRemote reports whether some remote branch contains the commit checked out in path. It is
// the test for a detached checkout (a review of someone's branch), which has no branch to merge.
func HeadOnRemote(path string) bool {
	out, err := git(path, "branch", "-r", "--contains", "HEAD")
	return err == nil && strings.TrimSpace(out) != ""
}

// LastActivity is when the worktree's checkout last changed: the newest of its HEAD log, its
// index and its HEAD, which git touches on commit, checkout, add and reset. Zero when git cannot
// say, which callers must read as "just now".
func LastActivity(path string) time.Time {
	dir, err := git(path, "rev-parse", "--absolute-git-dir")
	if err != nil || dir == "" {
		return time.Time{}
	}
	var newest time.Time
	for _, name := range []string{"logs/HEAD", "index", "HEAD"} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	return newest
}

// MainRoot is the main working tree of the repository dir belongs to, whether dir is that tree
// or one of its linked worktrees. "" when dir is not in a repository or the repository is bare.
func MainRoot(dir string) string {
	common, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || filepath.Base(common) != ".git" {
		return ""
	}
	return filepath.Dir(common)
}

// IgnoredEntries lists what git ignores in the worktree at path, relative to it. A directory that
// is ignored whole comes back as one entry ending in "/", so a dependency tree is one line and
// not a hundred thousand.
func IgnoredEntries(path string) []string {
	out, err := git(path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}
