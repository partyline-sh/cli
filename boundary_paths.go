package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// orphanMarker is a repository that carries a boundary marker whose policy is in no readable
// boundaries file: the files were deleted or emptied, or the repository came from elsewhere. It
// is inside a boundary, and what that boundary allows is unknown.
type orphanMarker struct{ repo, common, id string }

func (o *orphanMarker) Error() string {
	return fmt.Sprintf("the repository %s carries a boundary marker (%s), and no boundary in %s has its id, so what the boundary allows is unknown. Declare it again with `ptln boundary add %s`, or remove the marker with `ptln boundary rm %s`",
		o.repo, filepath.Join(o.common, boundaryMarkerName), boundariesPath(), o.repo, o.repo)
}

// repoTopOf is the folder a boundary on the repository found at top is listed under: the main
// checkout for a worktree, the working folder for a submodule, the repository for a bare one.
func repoTopOf(top, common string) string {
	switch {
	case filepath.Base(common) == ".git":
		return filepath.Dir(common)
	case strings.Contains(filepath.ToSlash(common), "/.git/modules/"):
		return top
	}
	return common
}

// boundaryRoot is what `ptln boundary add <dir>` declares: the repository dir is in, with its
// common directory, else dir itself (common "").
func boundaryRoot(dir string) (path, common string, err error) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", dir)
	}
	at := resolveDir(dir)
	for _, top := range ancestors(at) {
		if repoCommonDirFS(top) == "" {
			continue
		}
		if common, err = gitCommonDir(top); err != nil {
			return "", "", fmt.Errorf("git could not be asked which repository %s belongs to (%v)", top, err)
		}
		return repoTopOf(top, common), common, nil
	}
	return at, "", nil
}

// resolveDir is dir as an absolute path with its links resolved. A directory that is gone (a
// removed worktree) is resolved through the nearest directory above it that exists.
func resolveDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = filepath.Clean(dir)
	}
	exists, rest := abs, ""
	for {
		if _, err := os.Stat(exists); err == nil || exists == filepath.Dir(exists) {
			break
		}
		exists, rest = filepath.Dir(exists), filepath.Join(filepath.Base(exists), rest)
	}
	if real, err := filepath.EvalSymlinks(exists); err == nil {
		return filepath.Join(real, rest)
	}
	return abs
}

// ancestors is dir and every directory above it, nearest first.
func ancestors(dir string) []string {
	chain := []string{dir}
	for dir != filepath.Dir(dir) {
		dir = filepath.Dir(dir)
		chain = append(chain, dir)
	}
	return chain
}

// sameOnDisk: a and b are the same directory on disk, however each path is spelled.
func sameOnDisk(a, b string) bool {
	ia, erra := os.Stat(a)
	ib, errb := os.Stat(b)
	return erra == nil && errb == nil && os.SameFile(ia, ib)
}

func pathUnder(path, parent string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
