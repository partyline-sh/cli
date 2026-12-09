package gitwt

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// cloneRepo is a repository with the kinds of file a clone has to get right, and a working
// tree that holds ignored dependency folders. Git reads no configuration but the test's own.
func cloneRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	for _, kv := range []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"} {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	root := filepath.Join(t.TempDir(), "acme repo") // a space in every path
	write(t, root, "README.md", "one\n")
	write(t, root, "src/main.go", "package main\n")
	write(t, root, "dir with space/naïve ☃.txt", "snow\n")
	write(t, root, "bin/run.sh", "#!/bin/sh\n")
	write(t, root, ".gitignore", "node_modules/\n.venv/\nlogs/\n")
	write(t, root, "web/package.json", "{}\n")
	if err := os.Chmod(filepath.Join(root, "bin/run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"link-to-file": "README.md", "link-to-dir": "src", "dangling": "nowhere/at all"} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	gitDo(t, root, "init", "-q", "-b", "main")
	gitDo(t, root, "add", ".")
	gitDo(t, root, "commit", "-q", "-m", "one")
	// Ignored: two dependency folders, and a folder that is not one.
	write(t, root, "node_modules/pkg/index.js", "module.exports = 1\n")
	write(t, root, "web/node_modules/dep/dep.js", "dep\n")
	write(t, root, "logs/today.log", "noise\n")
	if err := os.Symlink("../pkg/index.js", filepath.Join(root, "node_modules/pkg/self")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "node_modules/pkg/index.js"), filepath.Join(root, "node_modules/pkg/hard.js")); err != nil {
		t.Fatal(err)
	}
	return root
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func gitDo(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// atHead fails unless the worktree is exactly its commit: nothing modified, staged, missing or
// untracked, by git's own account after it has read every file again.
func atHead(t *testing.T, wt string) {
	t.Helper()
	gitDo(t, wt, "update-index", "--really-refresh")
	if out := gitDo(t, wt, "status", "--porcelain", "--untracked-files=all"); out != "" {
		t.Fatalf("worktree is not at its commit:\n%s", out)
	}
	if out := gitDo(t, wt, "diff", "HEAD", "--stat"); out != "" {
		t.Fatalf("worktree differs from HEAD:\n%s", out)
	}
}

// clones reports whether this file system clones, and says so in the test's output: on one
// that does not, every test below is a test of the plain checkout.
func clones(t *testing.T, repo string) bool {
	t.Helper()
	ok := CloneAvailable(repo, filepath.Dir(repo))
	t.Logf("copy-on-write clone available here: %v", ok)
	return ok
}

func TestCloneCleanSource(t *testing.T) {
	repo := cloneRepo(t)
	cow := clones(t, repo)
	// A file's own permission bits are not git's: the clone must come out as a checkout would.
	if err := os.Chmod(filepath.Join(repo, "README.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A clone keeps its source's modification time on APFS, a file git writes gets a new one:
	// an old time on the source shows whether git trusted the clones or wrote over them.
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(repo, "src/main.go"), old, old); err != nil {
		t.Fatal(err)
	}
	gitDo(t, repo, "update-index", "--refresh")
	res, err := CreateWith(repo, "feat/clean", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(res.Path, "src/main.go")); cow && runtime.GOOS == "darwin" && (err != nil || !fi.ModTime().Equal(old)) {
		t.Fatalf("git wrote over a clone it should have taken as unchanged: modified %v, %v", fi.ModTime(), err)
	}
	if out := gitDo(t, res.Path, "status", "--porcelain", "--untracked-files=all"); out != "" {
		t.Fatalf("status straight after creation:\n%s", out)
	}
	atHead(t, res.Path)
	if res.Blocker != "" || res.Cloned != cow || len(res.Deps) != 0 {
		t.Fatalf("report: %+v (clone available: %v)", res.Report, cow)
	}
	if cow && res.Files != 9 { // 6 files and 3 links
		t.Fatalf("cloned %d files, want 9", res.Files)
	}
	if got := read(t, res.Path, "dir with space/naïve ☃.txt"); got != "snow\n" {
		t.Fatalf("unicode path: %q", got)
	}
	for link, to := range map[string]string{"link-to-file": "README.md", "link-to-dir": "src", "dangling": "nowhere/at all"} {
		if got, err := os.Readlink(filepath.Join(res.Path, link)); err != nil || got != to {
			t.Fatalf("%s: %q, %v", link, got, err)
		}
	}
	plain, execMode := newFileModes(res.Path)
	for rel, want := range map[string]os.FileMode{"README.md": plain, "bin/run.sh": execMode} {
		if fi, err := os.Stat(filepath.Join(res.Path, rel)); err != nil || fi.Mode().Perm() != want {
			t.Fatalf("%s: mode %v, want %v", rel, fi.Mode().Perm(), want)
		}
	}
	// Nothing git ignores came along unasked.
	for _, rel := range []string{"node_modules", "web/node_modules", "logs"} {
		if _, err := os.Lstat(filepath.Join(res.Path, rel)); err == nil {
			t.Fatalf("%s was brought without being asked for", rel)
		}
	}
	if out := gitDo(t, repo, "status", "--porcelain"); out != "" {
		t.Fatalf("the source changed:\n%s", out)
	}
}

func TestCloneDirtySource(t *testing.T) {
	repo := cloneRepo(t)
	clones(t, repo)
	write(t, repo, "README.md", "edited, not committed\n")
	write(t, repo, "src/main.go", "package main // staged\n")
	gitDo(t, repo, "add", "src/main.go")
	write(t, repo, "new-untracked.txt", "new\n")
	write(t, repo, "staged-new.txt", "staged\n")
	gitDo(t, repo, "add", "staged-new.txt")
	for _, gone := range []string{"bin/run.sh", "link-to-file"} {
		if err := os.Remove(filepath.Join(repo, gone)); err != nil {
			t.Fatal(err)
		}
	}
	// A link where the commit has a file, and a file where it has a link.
	os.Remove(filepath.Join(repo, "web/package.json"))
	if err := os.Symlink("../README.md", filepath.Join(repo, "web/package.json")); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(repo, "dangling"))
	write(t, repo, "dangling", "now a file\n")
	before := gitDo(t, repo, "status", "--porcelain")

	res, err := CreateWith(repo, "dirty", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	atHead(t, res.Path)
	if got := read(t, res.Path, "README.md"); got != "one\n" {
		t.Fatalf("README.md carries the source's edit: %q", got)
	}
	if got := read(t, res.Path, "src/main.go"); got != "package main\n" {
		t.Fatalf("src/main.go carries the source's staged edit: %q", got)
	}
	if fi, err := os.Stat(filepath.Join(res.Path, "bin/run.sh")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Fatalf("a file deleted in the source is missing or not executable: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(res.Path, "web/package.json")); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("web/package.json should be a plain file: %v", err)
	}
	for _, rel := range []string{"new-untracked.txt", "staged-new.txt"} {
		if _, err := os.Lstat(filepath.Join(res.Path, rel)); err == nil {
			t.Fatalf("%s is not in the commit and was brought", rel)
		}
	}
	if after := gitDo(t, repo, "status", "--porcelain"); after != before {
		t.Fatalf("the source changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if got := read(t, repo, "README.md"); got != "edited, not committed\n" {
		t.Fatalf("the source's edit was lost: %q", got)
	}
}

func TestCloneSourceOnAnotherCommit(t *testing.T) {
	repo := cloneRepo(t)
	clones(t, repo)
	gitDo(t, repo, "branch", "old")
	write(t, repo, "README.md", "two\n")
	write(t, repo, "added-later.txt", "later\n")
	gitDo(t, repo, "rm", "-q", "src/main.go")
	gitDo(t, repo, "add", ".")
	gitDo(t, repo, "commit", "-q", "-m", "two")

	// The branch `old` exists, so the worktree is at it, one commit behind the source.
	res, err := CreateWith(repo, "old", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	atHead(t, res.Path)
	if got, want := gitDo(t, res.Path, "rev-parse", "HEAD"), gitDo(t, repo, "rev-parse", "old"); got != want {
		t.Fatalf("HEAD %s, want %s", got, want)
	}
	if got := read(t, res.Path, "README.md"); got != "one\n" {
		t.Fatalf("README.md is the source's commit's: %q", got)
	}
	if got := read(t, res.Path, "src/main.go"); got != "package main\n" {
		t.Fatalf("src/main.go: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(res.Path, "added-later.txt")); err == nil {
		t.Fatal("a file of the source's commit only was brought")
	}
	if cow := CloneAvailable(repo, filepath.Dir(repo)); cow && res.Files != 7 { // all but README.md and src/main.go
		t.Fatalf("cloned %d files, want the 7 the two commits share", res.Files)
	}
}

func TestCloneDependencyFolders(t *testing.T) {
	repo := cloneRepo(t)
	cow := clones(t, repo)
	// Ignored, and named like a dependency folder, but in a folder the commit does not have.
	write(t, repo, "scratch/node_modules/x.js", "x\n")
	big := filepath.Join(repo, "node_modules/pkg/sparse.bin")
	if f, err := os.Create(big); err != nil || f.Truncate(8<<20) != nil || f.Close() != nil {
		t.Fatal("sparse file", err)
	}

	res, err := CreateWith(repo, "deps", "", Options{Deps: true})
	if err != nil {
		t.Fatal(err)
	}
	atHead(t, res.Path)
	slices.Sort(res.Deps)
	if !cow {
		if len(res.Deps) != 0 {
			t.Fatalf("no clone here, yet folders were brought (copied?): %v", res.Deps)
		}
		if _, err := os.Lstat(filepath.Join(res.Path, "node_modules")); err == nil {
			t.Fatal("node_modules was copied on a file system that cannot clone")
		}
		return
	}
	if want := []string{"node_modules", "web/node_modules"}; !slices.Equal(res.Deps, want) {
		t.Fatalf("cloned %v, want %v", res.Deps, want)
	}
	if got := read(t, res.Path, "node_modules/pkg/index.js"); got != "module.exports = 1\n" {
		t.Fatalf("index.js: %q", got)
	}
	if got := read(t, res.Path, "web/node_modules/dep/dep.js"); got != "dep\n" {
		t.Fatalf("dep.js: %q", got)
	}
	if got, err := os.Readlink(filepath.Join(res.Path, "node_modules/pkg/self")); err != nil || got != "../pkg/index.js" {
		t.Fatalf("link inside node_modules: %q, %v", got, err)
	}
	if fi, err := os.Stat(filepath.Join(res.Path, "node_modules/pkg/sparse.bin")); err != nil || fi.Size() != 8<<20 {
		t.Fatalf("sparse file: %v", err)
	}
	for _, rel := range []string{"logs", "scratch"} {
		if _, err := os.Lstat(filepath.Join(res.Path, rel)); err == nil {
			t.Fatalf("%s is not a dependency folder of a tracked folder and was brought", rel)
		}
	}
	// A file that was a hard link in the source is its own file here, and the source's too.
	write(t, res.Path, "node_modules/pkg/hard.js", "changed in the worktree\n")
	for _, rel := range []string{"node_modules/pkg/index.js", "node_modules/pkg/hard.js"} {
		if got := read(t, repo, rel); got != "module.exports = 1\n" {
			t.Fatalf("writing in the worktree changed the source's %s: %q", rel, got)
		}
	}
}

// A clone shares blocks until one side writes. Writing in place on either side must not show
// on the other.
func TestCloneIsolation(t *testing.T) {
	repo := cloneRepo(t)
	clones(t, repo)
	res, err := CreateWith(repo, "isolated", "", Options{Deps: true})
	if err != nil {
		t.Fatal(err)
	}
	inPlace := func(path, text string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(text); err != nil || f.Close() != nil {
			t.Fatal(err)
		}
	}
	inPlace(filepath.Join(res.Path, "README.md"), "written in the worktree\n")
	inPlace(filepath.Join(repo, "src/main.go"), "// written in the source\n")
	if got := read(t, repo, "README.md"); got != "one\n" {
		t.Fatalf("the source saw the worktree's write: %q", got)
	}
	if got := read(t, res.Path, "src/main.go"); got != "package main\n" {
		t.Fatalf("the worktree saw the source's write: %q", got)
	}
	if out := gitDo(t, res.Path, "status", "--porcelain"); out != "M README.md" {
		t.Fatalf("worktree status: %q", out)
	}
	if out := gitDo(t, repo, "status", "--porcelain"); out != "M src/main.go" {
		t.Fatalf("source status: %q", out)
	}
}

// PARTYLINE_WORKTREE_COW=0 is the plain checkout on any file system, and brings no folders:
// they are cloned or left.
func TestCloneTurnedOff(t *testing.T) {
	repo := cloneRepo(t)
	t.Setenv("PARTYLINE_WORKTREE_COW", " 0 ")
	if CloneAvailable(repo, filepath.Dir(repo)) {
		t.Fatal("clone available with it turned off")
	}
	res, err := CreateWith(repo, "plain", "", Options{Deps: true})
	if err != nil {
		t.Fatal(err)
	}
	atHead(t, res.Path)
	if res.Cloned || res.Files != 0 || len(res.Deps) != 0 || res.Blocker != "" {
		t.Fatalf("report: %+v", res.Report)
	}
	if _, err := os.Lstat(filepath.Join(res.Path, "node_modules")); err == nil {
		t.Fatal("node_modules was brought with cloning off")
	}
	if got := read(t, res.Path, "src/main.go"); got != "package main\n" {
		t.Fatalf("src/main.go: %q", got)
	}
}

// What a clone is not trusted with is checked out by git, and the reason is reported.
func TestCloneBlockers(t *testing.T) {
	cases := []struct {
		name, want string
		setup      func(t *testing.T, repo string)
		check      func(t *testing.T, wt string)
	}{
		{name: "sparse-checkout", want: "the repository uses sparse-checkout", setup: func(t *testing.T, repo string) {
			gitDo(t, repo, "config", "core.sparseCheckout", "true")
		}},
		{name: "per-worktree configuration", want: "the repository uses per-worktree configuration", setup: func(t *testing.T, repo string) {
			gitDo(t, repo, "config", "extensions.worktreeConfig", "true")
		}},
		{name: "submodule", want: "the repository has submodules", setup: func(t *testing.T, repo string) {
			gitDo(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+gitDo(t, repo, "rev-parse", "HEAD")+",sub")
			gitDo(t, repo, "commit", "-q", "-m", "a submodule")
		}},
		{name: "filter", want: "the repository's files pass through a filter, such as Git LFS (assets/.gitattributes)", setup: func(t *testing.T, repo string) {
			write(t, repo, "assets/.gitattributes", "*.bin filter=acme diff=acme -text\n")
			gitDo(t, repo, "add", ".")
			gitDo(t, repo, "commit", "-q", "-m", "filtered files")
		}},
		{name: "post-checkout hook", want: "the repository has a post-checkout hook", setup: func(t *testing.T, repo string) {
			hook := filepath.Join(repo, ".git", "hooks", "post-checkout")
			if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hook, []byte("#!/bin/sh\necho ran > hook-ran\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, check: func(t *testing.T, wt string) {
			// git ran it, which it only does for its own checkout.
			if got := read(t, wt, "hook-ran"); got != "ran\n" {
				t.Fatalf("hook output: %q", got)
			}
			os.Remove(filepath.Join(wt, "hook-ran"))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := cloneRepo(t)
			c.setup(t, repo)
			want := c.want
			if !clones(t, repo) {
				want = "" // nothing could have been cloned, so there is nothing to explain
			}
			res, err := CreateWith(repo, "blocked", "", Options{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Blocker != want || res.Cloned {
				t.Fatalf("report: %+v\nwant blocker %q", res.Report, want)
			}
			if c.check != nil {
				c.check(t, res.Path)
			}
			if c.name != "submodule" { // git reports nothing for an empty submodule folder either way
				atHead(t, res.Path)
			}
			if got := read(t, res.Path, "README.md"); got != "one\n" {
				t.Fatalf("README.md: %q", got)
			}
		})
	}
}

// The file-by-file clone of a folder (Linux, and macOS when clonefile refuses a folder): the
// same tree, or an error and never a copy.
func TestCloneTreeWalk(t *testing.T) {
	repo := cloneRepo(t)
	cow := clones(t, repo)
	src, dst := filepath.Join(repo, "node_modules"), filepath.Join(filepath.Dir(repo), "walked")
	if err := os.Chmod(filepath.Join(src, "pkg"), 0o750); err != nil {
		t.Fatal(err)
	}
	err := cloneTreeWalk(context.Background(), src, dst)
	if !cow {
		if err == nil {
			t.Fatal("no clone here, yet the folder was brought")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, dst, "pkg/index.js"); got != "module.exports = 1\n" {
		t.Fatalf("index.js: %q", got)
	}
	if got, err := os.Readlink(filepath.Join(dst, "pkg/self")); err != nil || got != "../pkg/index.js" {
		t.Fatalf("link: %q, %v", got, err)
	}
	if fi, err := os.Stat(filepath.Join(dst, "pkg")); err != nil || fi.Mode().Perm() != 0o750 {
		t.Fatalf("folder mode: %v, %v", fi.Mode().Perm(), err)
	}
	// It does not write over what is there.
	if err := cloneTreeWalk(context.Background(), src, dst); err == nil {
		t.Fatal("cloned over an existing folder")
	}
}

// The source's index can be wrong about its own files (assume-unchanged hides an edit from
// git diff-files). The clone is read before it is trusted, so the edit does not arrive.
func TestCloneSourceThatMisreportsItself(t *testing.T) {
	repo := cloneRepo(t)
	cow := clones(t, repo)
	gitDo(t, repo, "update-index", "--assume-unchanged", "README.md")
	write(t, repo, "README.md", "edited behind git's back\n")
	if out := gitDo(t, repo, "diff-files", "--name-only"); out != "" {
		t.Fatalf("the edit was meant to be hidden: %q", out)
	}
	res, err := CreateWith(repo, "misreported", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	atHead(t, res.Path)
	if got := read(t, res.Path, "README.md"); got != "one\n" {
		t.Fatalf("README.md: %q", got)
	}
	if cow && res.Files != 8 {
		t.Fatalf("vouched for %d files, want 8 (all but README.md)", res.Files)
	}
}

// A repository whose objects are named by SHA-256 has a different index entry and checksum.
func TestCloneSHA256Repository(t *testing.T) {
	cloneRepo(t) // the environment
	repo := filepath.Join(t.TempDir(), "sha256")
	write(t, repo, "a/b.txt", "b\n")
	write(t, repo, "c.txt", "c\n")
	if out, err := exec.Command("git", "-C", repo, "init", "-q", "-b", "main", "--object-format=sha256").CombinedOutput(); err != nil {
		t.Skipf("this git has no SHA-256 repositories: %s", out)
	}
	gitDo(t, repo, "add", ".")
	gitDo(t, repo, "commit", "-q", "-m", "one")
	cow := clones(t, repo)
	res, err := CreateWith(repo, "side", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	atHead(t, res.Path)
	if res.Cloned != cow || (cow && res.Files != 2) {
		t.Fatalf("report: %+v", res.Report)
	}
}

// The index written here is one git reads as its own: same entries, same ids, in git's order,
// and git finds nothing to refresh.
func TestWrittenIndexIsGits(t *testing.T) {
	repo := cloneRepo(t)
	if !clones(t, repo) {
		t.Skip("no clone here: git writes the index")
	}
	// Names that sort differently by byte than by folder, and a long one.
	write(t, repo, "a.b", "1\n")
	write(t, repo, "a/b", "2\n")
	write(t, repo, "a-b", "3\n")
	write(t, repo, strings.Repeat("long/", 60)+strings.Repeat("n", 200), "4\n")
	gitDo(t, repo, "add", ".")
	gitDo(t, repo, "commit", "-q", "-m", "names")
	res, err := CreateWith(repo, "index", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := gitDo(t, res.Path, "ls-files", "-s"), gitDo(t, repo, "ls-files", "-s"); got != want {
		t.Fatalf("index entries:\n%s\nwant:\n%s", got, want)
	}
	if out := gitDo(t, res.Path, "update-index", "--refresh"); out != "" {
		t.Fatalf("git had entries to refresh: %s", out)
	}
	gitDo(t, res.Path, "fsck", "--no-dangling")
	atHead(t, res.Path)
}
