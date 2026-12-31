package gitwt

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Worktrees made by copy-on-write clone.
//
// `git worktree add` writes every tracked file again and leaves out everything git ignores, so a
// new worktree costs a full checkout, the disk for it, and then a dependency install. Where the
// file system can clone a file without copying its blocks (APFS clonefile, a reflink on btrfs or
// xfs), the files are cloned from the source working tree instead: `git worktree add
// --no-checkout`, clone, then the checkout git itself would have run.
//
// What makes the result right whatever the source holds:
//
//  1. Only a tracked file the source's index records at the target commit's mode and object, and
//     that `git diff-files` does not report, is cloned (matchingFiles). That is a saving, not
//     the guarantee: the source can be wrong about itself, or change while it is read.
//  2. Each clone is read in the new worktree and hashed as git hashes a blob. Only a file whose
//     id is the target commit's gets an index entry that says it is unchanged (clone_index.go);
//     any other is removed.
//  3. `git reset --hard`, the command `git worktree add` runs for its own checkout, then writes
//     every file the index does not vouch for: one the source had changed or lacked, one at
//     another commit, one git stores differently from its working copy (line endings).
//
// So a dirty source, or one on another commit, costs time and never content. Anything a clone
// cannot be trusted with is left to the plain `git worktree add` this replaced (clone_detect.go),
// as is a file system that cannot clone; that path is the old command, unchanged.
//
// The approach is the one in xAI's Grok Build (the xai-fast-worktree crate, Apache-2.0): no
// checkout, parallel clones, an index whose entries carry the clones' lstat. No code is taken
// from it.

// Options is what a caller may ask of a new worktree beyond its checkout.
type Options struct {
	// Deps also clones the dependency and build folders git ignores in the source (depNames).
	// They are only ever cloned, never copied, so they cost no disk until they change.
	Deps bool
}

// Report says how a worktree's files were put there.
type Report struct {
	Cloned  bool     // tracked files were cloned from the source working tree
	Files   int      // how many
	Deps    []string // the ignored folders cloned, relative to the worktree
	Blocker string   // why a repository that could have been cloned was checked out instead
}

// Result is a created worktree.
type Result struct {
	Path, Branch string
	Report
}

// cloneDisabled reports whether PARTYLINE_WORKTREE_COW turns cloning off: every worktree is
// then a plain checkout, and no dependency folder is brought.
func cloneDisabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PARTYLINE_WORKTREE_COW"))) {
	case "0", "off", "false", "no":
		return true
	}
	return false
}

// Plan is what was settled before `git worktree add`: the source, the commit the worktree will
// be at, and that commit's files.
type Plan struct {
	src    string
	commit string
	tree   map[string]treeEntry
}

// PlanClone decides whether the worktree for target, to be made under destParent, is cloned from
// the working tree at src. A nil plan is a plain checkout; why is set when a feature of the
// repository is the reason, and empty when cloning is off or the file system cannot do it (the
// repository is then not looked at).
func PlanClone(src, destParent, target string) (plan *Plan, why string) {
	if cloneDisabled() || !canClone(src, destParent) {
		return nil, ""
	}
	commit, err := git(src, "rev-parse", "--verify", "--quiet", target+"^{commit}")
	if err != nil || commit == "" {
		return nil, ""
	}
	if why = repoBlocker(src); why != "" {
		return nil, why
	}
	tree, err := readTree(src, commit)
	if err != nil {
		return nil, ""
	}
	if why = treeBlocker(src, tree); why != "" {
		return nil, why
	}
	return &Plan{src: src, commit: commit, tree: tree}, ""
}

// Populate fills the worktree at dst, made with --no-checkout, and leaves it as `git worktree
// add` would have: every tracked file at HEAD, the index matching. A clone that fails is not an
// error, the checkout at the end writes the file; a checkout that fails is.
func (p *Plan) Populate(ctx context.Context, dst string, opts Options) (Report, error) {
	var rep Report
	// The branch can have moved since the plan was made; then nothing is known to match.
	if head, err := gitCtx(ctx, dst, "rev-parse", "HEAD"); err == nil && head == p.commit && len(p.tree) > 0 {
		clean := cloneTracked(ctx, p, dst)
		// With no index, the reset writes every file again, over the clones.
		if err := writeIndex(dst, p.tree, clean); err == nil {
			rep.Files, rep.Cloned = len(clean), len(clean) > 0
		}
	}
	if out, err := gitCtx(ctx, dst, "reset", "--hard", "-q", "--no-recurse-submodules"); err != nil {
		return rep, fmt.Errorf("git reset --hard in %s: %v: %s", dst, err, out)
	}
	if opts.Deps {
		rep.Deps = cloneDeps(ctx, p.src, dst)
	}
	return rep, nil
}

// canClone reports whether a file in src can be cloned into dir. It clones the worktree's own
// .git entry (a file in a linked worktree, else .git/HEAD) and removes the clone.
func canClone(src, dir string) bool {
	from := filepath.Join(src, ".git")
	if fi, err := os.Lstat(from); err != nil {
		return false
	} else if fi.IsDir() {
		from = filepath.Join(from, "HEAD")
	}
	probe, err := os.CreateTemp(dir, ".ptln-clone-probe-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	probe.Close()
	os.Remove(name) // a clone needs a name that is not there yet
	defer os.Remove(name)
	return cloneFile(from, name) == nil
}

// CloneAvailable reports whether a worktree made under destParent would be cloned from src.
func CloneAvailable(src, destParent string) bool {
	return !cloneDisabled() && canClone(src, destParent)
}

// gitCtx is git, stopped when ctx is done.
func gitCtx(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// gitRaw is git's standard output, untrimmed: NUL-separated lists.
func gitRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	return cmd.Output()
}
