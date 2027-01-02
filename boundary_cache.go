package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Membership for the paths that ask many times a second: every phone read and every read of the
// chat room. With a boundary declared one answer costs a git process or two, and a live screen
// asks several times a frame. A launch, a feature switch and `ptln boundary check` do not come
// through here: they ask boundaryFor itself.
//
// An answer is kept for one resolved directory and served again only while nothing it rests on
// has changed and it is younger than boundaryCacheAge:
//
//   - the boundaries file, its mode metadata and the last-good list (boundary_store.go);
//   - for the directory and every directory above it, its .git entry and the boundary marker in
//     the repository it is the top of (boundary_repo.go);
//   - the folder of scratch records (boundary_scratch.go).
//
// These are compared on every call, by modification time and size, so a boundary declared with
// `ptln boundary add`, by editing the file, or by a marker arriving is seen by the next call.
// What they do not show (a worktree registered elsewhere, a repository moved) is bounded by the
// age. An answer that could not be given (an error) is never kept: it is asked again each time.

const boundaryCacheAge = 2 * time.Second

type boundaryCached struct {
	b     *boundary
	print string
	at    time.Time
}

var boundaryCache = struct {
	sync.Mutex
	answers map[string]boundaryCached
}{answers: map[string]boundaryCached{}}

// boundaryAsk is boundaryFor; a variable so a test can count the answers that were not cached.
var boundaryAsk = boundaryFor

func boundaryForCached(dir string) (*boundary, error) {
	at := resolveDir(dir)
	key, print := stateDir()+"\x00"+at, boundaryFingerprint(at)
	boundaryCache.Lock()
	c, ok := boundaryCache.answers[key]
	boundaryCache.Unlock()
	if ok && c.print == print && time.Since(c.at) < boundaryCacheAge {
		return copyBoundary(c.b), nil
	}
	b, err := boundaryAsk(dir)
	boundaryCache.Lock()
	defer boundaryCache.Unlock()
	if err != nil {
		delete(boundaryCache.answers, key)
		return nil, err
	}
	if len(boundaryCache.answers) > 512 {
		boundaryCache.answers = map[string]boundaryCached{}
	}
	// The fingerprint taken before asking: a change made while git ran is seen by the next call.
	boundaryCache.answers[key] = boundaryCached{b: copyBoundary(b), print: print, at: time.Now()}
	return b, nil
}

func copyBoundary(b *boundary) *boundary {
	if b == nil {
		return nil
	}
	c := *b
	return &c
}

// boundaryFingerprint is the state of everything on disk an answer for at rests on.
func boundaryFingerprint(at string) string {
	print := contentPrint(boundariesPath()) + contentPrint(boundaryModesPath()) + statPrint(boundariesListPath()) + statPrint(boundariesSeenPath()) + statPrint(scratchRecords())
	for _, dir := range ancestors(at) {
		git := statPrint(filepath.Join(dir, ".git"))
		if print += git; git != "-;" {
			if common := repoCommonDirFS(dir); common != "" {
				print += statPrint(filepath.Join(common, boundaryMarkerName))
			}
		}
	}
	return print
}

// contentPrint is statPrint plus a hash of the file's bytes, for the small rule files. A file
// rewritten with the same size inside one timestamp tick (HFS+ and FAT keep whole seconds) has the
// same stat; without the hash a cached process would keep enforcing the previous rules.
func contentPrint(path string) string {
	s := statPrint(path)
	if data, err := os.ReadFile(path); err == nil && len(data) <= 1<<20 {
		return s + fmt.Sprintf("%x;", sha256.Sum256(data))
	}
	return s
}

func statPrint(path string) string {
	info, err := os.Lstat(path)
	switch {
	case os.IsNotExist(err):
		return "-;"
	case err != nil:
		return "?" + err.Error() + ";"
	}
	return fmt.Sprintf("%d.%d.%o.%s;", info.ModTime().UnixNano(), info.Size(), info.Mode(), boundaryWriteID(info))
}
