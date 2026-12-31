package gitwt

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// What a clone is not trusted with. Each is left to git's own checkout, and named to the person.

// treeEntry is one file of a commit.
type treeEntry struct{ mode, oid string }

const (
	modeLink    = "120000"
	modeGitlink = "160000"
)

// readTree lists every file of commit.
func readTree(repo, commit string) (map[string]treeEntry, error) {
	out, err := gitRaw(context.Background(), repo, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	tree := map[string]treeEntry{}
	for _, rec := range bytes.Split(out, []byte{0}) {
		// <mode> SP <type> SP <object> TAB <path>
		meta, name, ok := strings.Cut(string(rec), "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 {
			continue
		}
		tree[name] = treeEntry{mode: f[0], oid: f[2]}
	}
	return tree, nil
}

// repoBlocker is the feature of the repository at src that rules a clone out, or "".
func repoBlocker(src string) string {
	// One call for the settings, one for the paths.
	cfg := map[string]string{}
	out, _ := git(src, "config", "--type=path", "--get-regexp", `^(core\.sparsecheckout|extensions\.worktreeconfig|core\.attributesfile)$`)
	for _, ln := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(ln, " ")
		cfg[strings.ToLower(k)] = strings.TrimSpace(v)
	}
	on := func(key string) bool {
		switch strings.ToLower(cfg[key]) {
		case "true", "yes", "on", "1":
			return true
		}
		return false
	}
	if on("core.sparsecheckout") {
		return "the repository uses sparse-checkout"
	}
	// Per-worktree configuration can make the same commit check out as different bytes here
	// (line endings, sparse patterns), so a file that is right there may not be right here.
	if on("extensions.worktreeconfig") {
		return "the repository uses per-worktree configuration"
	}
	paths, err := git(src, "rev-parse", "--path-format=absolute", "--git-path", "hooks/post-checkout", "--git-path", "info/attributes")
	hook, info, ok := strings.Cut(paths, "\n")
	if err != nil || !ok {
		return "git could not say where the repository's hooks are"
	}
	// `git worktree add` runs this hook after its checkout and not with --no-checkout.
	if fi, err := os.Stat(hook); err == nil && !fi.IsDir() {
		return "the repository has a post-checkout hook"
	}
	attrs := []string{info}
	if p := cfg["core.attributesfile"]; p != "" {
		attrs = append(attrs, p)
	} else if x := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); x != "" {
		// XDG_CONFIG_HOME is the desktop convention's, read because git looks there for the
		// attributes that apply to every repository.
		attrs = append(attrs, filepath.Join(x, "git", "attributes"))
	} else if home, err := os.UserHomeDir(); err == nil {
		attrs = append(attrs, filepath.Join(home, ".config", "git", "attributes"))
	}
	for _, p := range attrs {
		if b, err := os.ReadFile(p); err == nil && namesFilter(b) {
			return "the repository's files pass through a filter (" + p + ")"
		}
	}
	return ""
}

// treeBlocker is the feature of the commit's files that rules a clone out, or "".
func treeBlocker(repo string, tree map[string]treeEntry) string {
	for name, e := range tree {
		if e.mode == modeGitlink {
			return "the repository has submodules"
		}
		if path.Base(name) != ".gitattributes" {
			continue
		}
		b, err := gitRaw(context.Background(), repo, "cat-file", "blob", e.oid)
		if err != nil || namesFilter(b) {
			return "the repository's files pass through a filter, such as Git LFS (" + name + ")"
		}
	}
	return ""
}

// namesFilter reports whether attributes text sets a filter on anything.
func namesFilter(attributes []byte) bool { return bytes.Contains(attributes, []byte("filter=")) }
