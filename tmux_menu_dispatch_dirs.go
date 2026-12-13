package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// What the Folder field's menu lists, read off the paint path. Only the names of folders are
// read: never a file's name, never anything inside a file. A folder is read up to
// dispatchDirCap entries, so one with tens of thousands costs no more than that, and nothing is
// walked: a link is asked once whether it leads to a folder, so a link that leads back to
// itself or above itself is one row or none, never a loop.

var (
	dispatchDirCap  = 2000 // entries read from one folder
	dispatchRowsMax = 200  // rows a menu holds; it shows a few and scrolls
)

// dispatchListDirs is the names of dir's folders among its first dispatchDirCap entries, in the
// order the file system gives them; capped says there were more entries than that.
func dispatchListDirs(dir string) (names []string, capped bool, err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	entries, err := f.ReadDir(dispatchDirCap)
	if len(entries) == 0 && err != nil && err != io.EOF { // io.EOF is an empty folder
		return nil, false, err
	}
	for _, e := range entries {
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			fi, err := os.Stat(filepath.Join(dir, e.Name())) // fails on a link that loops
			isDir = err == nil && fi.IsDir()
		}
		if isDir {
			names = append(names, e.Name())
		}
	}
	if len(entries) == dispatchDirCap {
		more, _ := f.ReadDir(1)
		capped = len(more) > 0
	}
	return names, capped, nil
}

// dispatchRepoMark says whether dir is itself a checkout (it has a .git) and on which branch,
// from its HEAD file. No git process, and no walk up to a repository above it.
func dispatchRepoMark(dir string) (branch string, repo bool) {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return "", false
	}
	return dispatchHead(dir)
}

// dispatchNotDir says why path cannot be a task's folder, or "".
func dispatchNotDir(path string) string {
	fi, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		return "no such folder: " + tildeHome(path)
	case err != nil:
		return "cannot be read: " + firstLineOf(err.Error())
	case !fi.IsDir():
		return "a file, not a folder: " + tildeHome(path)
	}
	return ""
}

// folderMatch is the names that complete seg, the ones that start with it first (whatever the
// case) and then the ones that only hold it; hidden folders only for a seg that starts with a dot.
func folderMatch(names []string, seg string) []string {
	low := strings.ToLower(seg)
	var starts, holds []string
	for _, name := range names {
		if strings.HasPrefix(name, ".") && !strings.HasPrefix(seg, ".") {
			continue
		}
		switch n := strings.ToLower(name); {
		case strings.HasPrefix(n, low):
			starts = append(starts, name)
		case strings.Contains(n, low):
			holds = append(holds, name)
		}
	}
	byName := func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
	slices.SortStableFunc(starts, byName)
	slices.SortStableFunc(holds, byName)
	return append(starts, holds...)
}

// dispatchFolderMenu is the menu for q: the folders that complete the typed path, or, with
// nothing typed, the highlighted session's folder, the open sessions', the ones tasks were last
// started in, and the home folder's own.
func dispatchFolderMenu(d *menuDispatchActs, q folderQuery) (rows []folderRow, note string) {
	parent, seg, label := q.home, "", func(name string) string { return name }
	if q.input == "" {
		rows = append(rows, folderRow{path: q.follow, label: "follow highlighted session", tag: dispatchTilde(q.home, q.follow), follow: true})
		seen := []string{}
		quick := func(tag string, dirs []string) {
			for _, dir := range dirs {
				if !slices.Contains(seen, dir) && len(rows) < dispatchRowsMax {
					seen = append(seen, dir)
					rows = append(rows, folderRow{path: dir, label: dispatchTilde(q.home, dir), tag: tag})
				}
			}
		}
		quick("open session", q.open)
		quick("recent", d.recent())
		label = func(name string) string { return dispatchTilde(q.home, filepath.Join(q.home, name)) }
	} else {
		head := q.input
		if i := strings.LastIndex(q.input, "/"); i >= 0 {
			head, seg = q.input[:i+1], q.input[i+1:]
		} else if q.input != "~" {
			head, seg = "", q.input
		}
		parent = folderExpand(q.home, head)
	}
	names, capped, err := d.dirs(parent)
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist): // a folder that is not there has no folders
		note = "cannot be read: " + firstLineOf(err.Error())
	case capped:
		note = fmt.Sprintf("showing first %d entries: type more of the name", dispatchDirCap)
	}
	for _, name := range folderMatch(names, seg) {
		path := filepath.Join(parent, name)
		if len(rows) >= dispatchRowsMax {
			break
		}
		if !slices.ContainsFunc(rows, func(r folderRow) bool { return r.path == path && !r.follow }) {
			rows = append(rows, folderRow{path: path, label: label(name)})
		}
	}
	for i := range rows {
		rows[i].branch, rows[i].repo = d.mark(rows[i].path)
	}
	return rows, note
}
