package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Tab completion of a folder typed in the boundary form (tmux_menu_bound_form_folders.go).

// completeFolder completes a typed folder: the one folder that matches whole, else as far as the
// matches agree, with up to three of them to show.
func completeFolder(input string) (string, []string) {
	path := typedFolder(input)
	dir, prefix := filepath.Dir(path), filepath.Base(path)
	if strings.HasSuffix(input, "/") || input == "~" {
		dir, prefix = path, ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return input, nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), prefix) && (prefix != "" || !strings.HasPrefix(e.Name(), ".")) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return input, nil
	}
	common := names[0]
	for _, n := range names[1:] {
		for !strings.HasPrefix(n, common) {
			common = common[:len(common)-1]
		}
	}
	to := tildeHome(filepath.Join(dir, common))
	if len(names) == 1 {
		return to + "/", nil
	}
	var cands []string
	for _, n := range names[:min(len(names), 3)] {
		cands = append(cands, tildeHome(filepath.Join(dir, n))+"/")
	}
	return to, cands
}

// typedFolder is a typed folder as a path: ~ for the home folder, relative to here.
func typedFolder(p string) string {
	if p == "~" {
		p = "~/"
	}
	p = expandHome(p)
	if abs, err := filepath.Abs(p); err == nil && p != "" {
		return abs
	}
	return p
}
