package gitwt

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Dependency and build folders: what a fresh worktree lacks before it can build or run, and what
// git ignores. They are cloned from the source working tree and never copied, so a file system
// that cannot clone gets none and no disk is used until a file changes.
//
// A cloned folder is the source's as it was: installed for the source's commit, and holding
// whatever absolute paths its tools wrote (a Python virtual environment's scripts name the
// source's interpreter). It is a head start for the package manager, not a substitute for it.

// depNames are the folders taken, by name, wherever git ignores one whole.
var depNames = map[string]bool{
	"node_modules": true, ".venv": true, "venv": true, "target": true, "vendor": true,
	".next": true, ".nuxt": true, ".svelte-kit": true, ".turbo": true, ".gradle": true,
	".build": true, "Pods": true,
}

// cloneDeps clones the source's ignored dependency folders into dst and returns the ones it
// cloned. A folder is taken only where its parent is already in dst (a tracked folder) and
// nothing is at its path; one that cannot be cloned whole is removed again.
func cloneDeps(ctx context.Context, src, dst string) []string {
	// --directory: a folder ignored whole is one entry ending in "/", and is not walked.
	out, err := gitRaw(ctx, src, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil
	}
	var cloned []string
	for _, rec := range strings.Split(string(out), "\x00") {
		name, isDir := strings.CutSuffix(rec, "/")
		if !isDir || !depNames[path.Base(name)] || ctx.Err() != nil {
			continue
		}
		from, to := filepath.Join(src, filepath.FromSlash(name)), filepath.Join(dst, filepath.FromSlash(name))
		if fi, err := os.Lstat(from); err != nil || !fi.IsDir() {
			continue
		}
		if fi, err := os.Lstat(filepath.Dir(to)); err != nil || !fi.IsDir() {
			continue
		}
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if err := cloneTree(ctx, from, to); err != nil {
			_ = os.RemoveAll(to)
			continue
		}
		cloned = append(cloned, name)
	}
	return cloned
}
