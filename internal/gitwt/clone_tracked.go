package gitwt

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// cloneWorkers bounds how many files are cloned at once.
func cloneWorkers() int { return max(1, min(runtime.GOMAXPROCS(0), 8)) }

// cloneTracked clones into dst the tracked files of the source that are already at the plan's
// commit, and returns the ones now in dst that it has read and found to be the commit's objects,
// each with its lstat. It writes nothing a checkout would not: only paths of the commit, never
// through a symbolic link, never over a file. Whatever it leaves out is written by the checkout
// that follows (Populate).
func cloneTracked(ctx context.Context, p *Plan, dst string) map[string]fileStat {
	names := matchingFiles(ctx, p)
	if len(names) == 0 {
		return nil
	}
	plain, exec := newFileModes(dst)
	if plain == 0 {
		return nil
	}
	// Folders first, one at a time: the workers then only ever create files.
	made := map[string]bool{}
	for _, name := range names {
		if dir := filepath.Dir(filepath.FromSlash(name)); dir != "." && !made[dir] {
			made[dir] = os.MkdirAll(filepath.Join(dst, dir), 0o777) == nil
		}
	}
	var mu sync.Mutex
	clean := make(map[string]fileStat, len(names))
	work := make(chan string)
	var wg sync.WaitGroup
	for range cloneWorkers() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name := range work {
				e := p.tree[name]
				want := plain
				if e.mode == "100755" {
					want = exec
				}
				from, to := filepath.Join(p.src, filepath.FromSlash(name)), filepath.Join(dst, filepath.FromSlash(name))
				if !cloneEntry(from, to, e.mode == modeLink, want) {
					continue
				}
				// The source can have changed since git was asked about it: read what arrived.
				st, ok := verified(to, e.oid, e.mode == modeLink)
				if !ok {
					os.Remove(to)
					continue
				}
				mu.Lock()
				clean[name] = st
				mu.Unlock()
			}
		}()
	}
feed:
	for _, name := range names {
		select {
		case work <- name:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	return clean
}

// matchingFiles is the paths of the plan's commit that the source working tree holds unchanged:
// its index has the same mode and object, and `git diff-files` does not report the path.
func matchingFiles(ctx context.Context, p *Plan) []string {
	index, err := gitRaw(ctx, p.src, "ls-files", "-s", "-z")
	if err != nil {
		return nil
	}
	changed, err := gitRaw(ctx, p.src, "diff-files", "--name-only", "-z")
	if err != nil {
		return nil
	}
	dirty := map[string]bool{}
	for _, name := range bytes.Split(changed, []byte{0}) {
		dirty[string(name)] = true
	}
	var names []string
	for _, rec := range bytes.Split(index, []byte{0}) {
		// <mode> SP <object> SP <stage> TAB <path>
		meta, name, ok := strings.Cut(string(rec), "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || f[2] != "0" || dirty[name] {
			continue
		}
		if e, in := p.tree[name]; in && e.mode == f[0] && e.oid == f[1] && e.mode != modeGitlink {
			names = append(names, name)
		}
	}
	return names
}

// cloneEntry clones one tracked file, or makes the same symbolic link, and reports whether it
// did. A source that is not the kind of file the commit records is left to the checkout.
func cloneEntry(src, dst string, link bool, want os.FileMode) bool {
	fi, err := os.Lstat(src)
	if err != nil {
		return false
	}
	if link {
		if fi.Mode()&os.ModeSymlink == 0 {
			return false
		}
		to, err := os.Readlink(src)
		return err == nil && os.Symlink(to, dst) == nil
	}
	if !fi.Mode().IsRegular() || cloneFile(src, dst) != nil {
		return false
	}
	// A clone carries the source's permission bits; a checkout would have used the umask's.
	if fi.Mode().Perm() != want && os.Chmod(dst, want) != nil {
		os.Remove(dst)
		return false
	}
	return true
}

// newFileModes is the permission bits a checkout gives a plain and an executable file in dir,
// read off a file made there. Zero when one cannot be made.
func newFileModes(dir string) (plain, exec os.FileMode) {
	name := filepath.Join(dir, ".ptln-mode-probe")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		return 0, 0
	}
	defer os.Remove(name)
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, 0
	}
	plain = fi.Mode().Perm()
	return plain, plain | (plain&0o444)>>2
}
