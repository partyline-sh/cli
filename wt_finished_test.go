package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/gitwt"
)

// wtRepo is a repository with an origin, a pushed main, and helpers to make worktrees in every
// state the rules tell apart.
type wtRepo struct {
	t    *testing.T
	root string
}

func (r wtRepo) git(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newWtRepo(t *testing.T) wtRepo {
	t.Helper()
	base := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	r := wtRepo{t: t, root: filepath.Join(base, "repo")}
	origin := filepath.Join(base, "origin.git")
	r.git(base, "init", "-q", "--bare", "-b", "main", origin)
	r.git(base, "init", "-q", "-b", "main", r.root)
	if err := os.WriteFile(filepath.Join(r.root, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(r.root, "add", ".")
	r.git(r.root, "commit", "-q", "-m", "first")
	r.git(r.root, "remote", "add", "origin", origin)
	r.git(r.root, "push", "-q", "-u", "origin", "main")
	r.git(r.root, "remote", "set-head", "origin", "main")
	return r
}

// worktree makes a linked worktree on a new branch with one commit of its own.
func (r wtRepo) worktree(name string) string {
	r.t.Helper()
	path := filepath.Join(filepath.Dir(r.root), "wt-"+name)
	r.git(r.root, "worktree", "add", "-q", "-b", name, path)
	if err := os.WriteFile(filepath.Join(path, name+".txt"), []byte(name+"\n"), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git(path, "add", ".")
	r.git(path, "commit", "-q", "-m", name)
	return path
}

// merge lands a branch on origin's main the way a merged pull request does.
func (r wtRepo) merge(branch string) {
	r.t.Helper()
	r.git(r.root, "merge", "-q", "--no-ff", "-m", "merge "+branch, branch)
	r.git(r.root, "push", "-q", "origin", "main")
}

func verdicts(vs []wtVerdict) map[string]wtVerdict {
	out := map[string]wtVerdict{}
	for _, v := range vs {
		out[filepath.Base(v.Path)] = v
	}
	return out
}

func TestFinishedWorktreesRemovesOnlyWhatCanLoseNothing(t *testing.T) {
	r := newWtRepo(t)
	merged := r.worktree("merged")
	r.worktree("unmerged")
	dirty := r.worktree("dirty")
	busy := r.worktree("busy")
	r.merge("merged")
	r.merge("dirty")
	r.merge("busy")
	if err := os.WriteFile(filepath.Join(dirty, "note.txt"), []byte("not committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A review checkout: detached, at a commit that is only on a remote branch.
	r.git(r.root, "push", "-q", "origin", "unmerged")
	review := filepath.Join(filepath.Dir(r.root), "wt-review")
	r.git(r.root, "worktree", "add", "-q", "--detach", review, "origin/unmerged")
	// A fresh worktree at main's own commit: "merged" by ancestry, and not finished at all.
	fresh := filepath.Join(filepath.Dir(r.root), "wt-fresh")
	r.git(r.root, "worktree", "add", "-q", "-b", "fresh", fresh)

	later := time.Now().Add(2 * worktreeIdle)
	got := verdicts(finishedWorktrees(r.root, later, []string{filepath.Join(busy, "sub")}))
	for name, want := range map[string]struct {
		remove bool
		why    string
	}{
		"wt-merged":   {true, "merged into main"},
		"wt-unmerged": {false, "not merged"},
		"wt-dirty":    {false, "uncommitted changes"},
		"wt-busy":     {false, "a session or terminal is in it"},
		"wt-review":   {true, "a checkout of a commit that is on the remote"},
		"wt-fresh":    {true, "merged into main"}, // a day idle, clean, nothing of its own: nothing to lose
	} {
		if v := got[name]; v.Remove != want.remove || v.Why != want.why {
			t.Errorf("%s: remove=%v why=%q, want remove=%v why=%q", name, v.Remove, v.Why, want.remove, want.why)
		}
	}
	// The same worktrees today: every one was touched within the day, so none may go.
	for name, v := range verdicts(finishedWorktrees(r.root, time.Now(), nil)) {
		if v.Remove {
			t.Errorf("%s would be removed minutes after it was made (%s)", name, v.Why)
		}
	}
	_ = merged
}

func TestSweepRemovesAFinishedWorktreeAndKeepsItsBranch(t *testing.T) {
	r := newWtRepo(t)
	path := r.worktree("done")
	if err := os.MkdirAll(filepath.Join(path, "node_modules", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, ".gitignore"), []byte("node_modules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(path, "add", ".gitignore")
	r.git(path, "commit", "-q", "-m", "ignore")
	r.merge("done")
	keep := r.worktree("open")

	later := time.Now().Add(2 * worktreeIdle)
	for _, v := range finishedWorktrees(r.root, later, nil) {
		if v.Remove {
			if err := gitwt.Remove(r.root, v.Path); err != nil {
				t.Fatal(err)
			}
			worktreeLog(later, v)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the merged worktree is still there: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("the unmerged worktree was removed: %v", err)
	}
	if out := r.git(r.root, "branch", "--list", "done"); !strings.Contains(out, "done") {
		t.Fatalf("the branch went with the worktree: %q", out)
	}
	log, err := os.ReadFile(filepath.Join(stateDir(), "worktree-cleanup.log"))
	if err != nil || !strings.Contains(string(log), path) || !strings.Contains(string(log), "merged into main") {
		t.Fatalf("no record of the removal: %v %q", err, log)
	}
}

func TestKnownRepositoriesResolveWorktreesToTheirMainTree(t *testing.T) {
	r := newWtRepo(t)
	wt := r.worktree("feature")
	plain := t.TempDir()
	repos := knownRepositories([]aiSession{{Cwd: wt}, {Cwd: r.root}, {Cwd: plain}, {Cwd: filepath.Join(plain, "gone")}}, []*loopRun{{Repo: wt}})
	if len(repos) != 1 || repos[0] != r.root {
		t.Fatalf("repositories = %v, want only %s", repos, r.root)
	}
}

func TestSweepWorktreesCanBeTurnedOff(t *testing.T) {
	t.Setenv(keepWorktreesEnv, "1")
	sweepWorktrees(time.Now().Add(2 * worktreeIdle)) // must return before it looks at anything
}

// git cannot restore an ignored file, so a worktree holding the only copy of one is kept.
func TestFinishedWorktreesKeepTheOnlyCopyOfAnIgnoredSecret(t *testing.T) {
	r := newWtRepo(t)
	if err := os.WriteFile(filepath.Join(r.root, ".gitignore"), []byte(".env\n.env.*\nnode_modules/\n*.pem\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(r.root, "add", ".gitignore")
	r.git(r.root, "commit", "-q", "-m", "ignore")
	r.git(r.root, "push", "-q", "origin", "main")
	if err := os.WriteFile(filepath.Join(r.root, ".env"), []byte("KEY=main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	write := func(dir, rel, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seeded := r.worktree("seeded") // .env copied from the main tree, untouched
	write(seeded, ".env", "KEY=main\n")
	write(seeded, "node_modules/pkg/.env", "inside an ignored directory\n")
	write(seeded, ".env.example", "KEY=\n")
	edited := r.worktree("edited") // .env changed here
	write(edited, ".env", "KEY=only-here\n")
	keyed := r.worktree("keyed") // a key made here
	write(keyed, "certs/dev.pem", "-----BEGIN-----\n")
	// A key in a directory that is ignored whole: git lists the directory as one entry.
	if err := os.WriteFile(filepath.Join(r.root, ".gitignore"), []byte(".env\n.env.*\nnode_modules/\n*.pem\nlocal/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(r.root, "add", ".gitignore")
	r.git(r.root, "commit", "-q", "-m", "ignore local")
	r.git(r.root, "push", "-q", "origin", "main")
	vault := r.worktree("vault")
	r.git(vault, "merge", "-q", "main")
	write(vault, "local/keys/signing.p8", "only here\n")
	deps := r.worktree("deps") // the same name inside a dependency tree is a package's sample
	r.git(deps, "merge", "-q", "main")
	write(deps, "local/node_modules/pkg/test.key", "a package's test key\n")
	for _, b := range []string{"seeded", "edited", "keyed", "vault", "deps"} {
		r.merge(b)
	}
	got := verdicts(finishedWorktrees(r.root, time.Now().Add(2*worktreeIdle), nil))
	if v := got["wt-seeded"]; !v.Remove {
		t.Errorf("a worktree whose .env is a copy of the main tree's was kept: %s", v.Why)
	}
	if v := got["wt-deps"]; !v.Remove {
		t.Errorf("a package's sample key inside a dependency directory kept the worktree: %s", v.Why)
	}
	for name, file := range map[string]string{"wt-edited": ".env", "wt-keyed": "certs/dev.pem", "wt-vault": "local/keys/signing.p8"} {
		if v := got[name]; v.Remove || !strings.Contains(v.Why, file) {
			t.Errorf("%s: remove=%v why=%q, want kept for %s", name, v.Remove, v.Why, file)
		}
	}
}

// A worktree made for a backlog item has nothing of its own until its loop starts, so it looks
// merged. It stays while a brief or batch waits for it, and when the backlog cannot be read.
func TestFinishedWorktreesKeepOnesTheBacklogWaitsFor(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := newWtRepo(t)
	path := func(name string) string { return filepath.Join(filepath.Dir(r.root), "wt-"+name) }
	for _, name := range []string{"batch", "idea", "free"} {
		r.git(r.root, "worktree", "add", "-q", "-b", name, path(name))
	}
	b := &backlog{Items: []backlogItem{
		{ID: "aaa111", Repo: "r", Kind: backlogBatch, Briefs: []string{"1", "2"}, Checkout: path("batch")},
		{ID: "bbb222", Repo: "r", Kind: backlogIdea, Idea: "later", Checkout: path("idea")},
	}}
	if err := os.MkdirAll(loopsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * worktreeIdle)
	got := verdicts(finishedWorktrees(r.root, later, nil))
	if v := got["wt-batch"]; v.Remove || !strings.Contains(v.Why, "aaa111") {
		t.Errorf("the batch's worktree: %+v", v)
	}
	for _, name := range []string{"wt-idea", "wt-free"} {
		if v := got[name]; !v.Remove {
			t.Errorf("%s was kept: %s", name, v.Why)
		}
	}
	if err := os.WriteFile(backlogPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, v := range verdicts(finishedWorktrees(r.root, later, nil)) {
		if v.Remove {
			t.Errorf("%s would be removed while the backlog cannot be read", name)
		}
	}
}
