package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"partyline.sh/partyline/internal/privatewords"
)

// pwCheck exits 0 when nothing listed is found, 1 when something is, 2 on a usage error or when no
// list exists (fail closed), 3 when the check could not run. With --hook a missing list is a note
// and exit 0, so a fresh clone still commits.
func pwCheck(p pwPaths, args []string, stdout, stderr io.Writer) int {
	mode, arg, hook := "", "", false
	lists := []string{p.userList, p.repoList}
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch a {
		case "--staged":
			mode = "staged"
		case "--range", "--text":
			mode, arg = a[2:], next()
		case "--tree":
			mode = "tree"
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				arg = next()
			}
		case "--list":
			lists = append(lists, next())
		case "--hook":
			hook = true
		default:
			fmt.Fprintf(stderr, "ptln private-words check: unknown argument %q\n", a)
			return 2
		}
	}
	if mode == "" || ((mode == "range" || mode == "text") && arg == "") {
		fmt.Fprintln(stderr, "usage: ptln private-words check --staged | --range <base> | --tree [dir] | --text <file|-> [--list <file>] [--hook]")
		return 2
	}
	entries, _, err := privatewords.LoadFiles(lists...)
	if err != nil {
		fmt.Fprintln(stderr, "ptln private-words:", err)
		return 3
	}
	if len(entries) == 0 {
		if hook {
			fmt.Fprintln(stderr, "private-words: no list yet, so nothing was checked. Create one with: ptln private-words suggest --write")
			return 0
		}
		fmt.Fprintln(stderr, "ptln private-words: no private words are listed (looked in "+strings.Join(nonEmpty(lists), ", ")+"); refusing to report clean")
		return 2
	}
	set := privatewords.NewSet(entries)
	var found []privatewords.Finding
	switch mode {
	case "staged", "range":
		found, err = pwCheckDiff(set, mode, arg)
	case "tree":
		found, err = pwCheckTree(set, arg)
	case "text":
		found, err = pwCheckText(set, arg, hook)
	}
	if err != nil {
		fmt.Fprintln(stderr, "ptln private-words:", err)
		return 3
	}
	for _, f := range found {
		fmt.Fprintln(stdout, f)
	}
	if hook && mode == "staged" {
		pwDailyNote(p, stderr)
	}
	if len(found) > 0 {
		fmt.Fprintf(stderr, "private-words: %d listed word(s) found. Take them out, or, if a line must keep one, end that line with a comment containing %s.\n", len(found), privatewords.AllowMarker)
		return 1
	}
	return 0
}

func nonEmpty(ss []string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func pwCheckDiff(set *privatewords.Set, mode, base string) ([]privatewords.Finding, error) {
	sel := []string{"--cached"}
	if mode == "range" {
		sel = []string{base + "...HEAD"}
	}
	diffArgs := append([]string{"-c", "core.quotePath=false", "diff", "-U0", "--no-color", "--no-ext-diff"}, sel...)
	diff, err := exec.Command("git", diffArgs...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff: %v", err)
	}
	names, err := exec.Command("git", append([]string{"-c", "core.quotePath=false", "diff", "--name-only", "--diff-filter=CRA", "-z"}, sel...)...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff --name-only: %v", err)
	}
	var out []privatewords.Finding
	for _, n := range strings.Split(string(names), "\x00") {
		if n != "" {
			out = append(out, set.Path(n)...)
		}
	}
	return append(out, set.Diff(string(diff))...), nil
}

// pwCheckTree checks every tracked file of the repository dir is in, or every file under dir
// when it is not in one (a tree about to be published, say).
func pwCheckTree(set *privatewords.Set, dir string) ([]privatewords.Finding, error) {
	if dir == "" {
		dir = "."
	}
	var files []string
	if out, err := exec.Command("git", "-C", dir, "ls-files", "-z").Output(); err == nil {
		for _, f := range strings.Split(string(out), "\x00") {
			if f != "" {
				files = append(files, f)
			}
		}
	} else {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				rel, _ := filepath.Rel(dir, path)
				files = append(files, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	skip := pwTreeSkips(dir)
	var found []privatewords.Finding
	for _, f := range files {
		if pwSkipped(skip, filepath.ToSlash(f)) {
			continue
		}
		found = append(found, set.Path(f)...)
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue // a tracked file deleted in the working tree
		}
		found = append(found, set.Text(f, string(b))...)
	}
	return found, nil
}

// pwTreeSkipFile, at the root of the tree checked, lists paths `check --tree` does not read: one
// glob per line (path.Match against the whole slash-separated path), `#` for a comment. It is for
// a file that must keep a listed word in its NAME for now, which no allow marker can cover. It is
// tracked, so every entry is visible in review, and only --tree reads it: --staged and --range
// still check every added line and file name.
const pwTreeSkipFile = ".private-words-skip"

func pwTreeSkips(dir string) []string {
	b, err := os.ReadFile(filepath.Join(dir, pwTreeSkipFile))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func pwSkipped(globs []string, file string) bool {
	for _, g := range globs {
		if ok, _ := path.Match(g, file); ok {
			return true
		}
	}
	return false
}

// pwCheckText checks a file, or standard input for "-". In a commit-msg hook, git's own comment
// lines are skipped: git removes them, and they list paths that are already checked.
func pwCheckText(set *privatewords.Set, file string, hook bool) ([]privatewords.Finding, error) {
	var b []byte
	var err error
	if file == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(file)
	}
	if err != nil {
		return nil, err
	}
	text := string(b)
	if hook {
		var kept []string
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, "#") {
				l = ""
			}
			kept = append(kept, l)
		}
		text = strings.Join(kept, "\n")
	}
	name := file
	if file == "-" {
		name = "(stdin)"
	}
	return set.Text(name, text), nil
}
