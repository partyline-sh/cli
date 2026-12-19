package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"partyline.sh/partyline/internal/clispec"
	"partyline.sh/partyline/internal/privatewords"
)

// `ptln private-words`: names that must never be committed. The logic is in internal/privatewords;
// this file resolves where the lists are and dispatches. The lists are never in a working tree:
// the user list is in the state directory, the repository list in the git common directory.

func privateWordsMain(args []string) { os.Exit(privateWordsRun(args, os.Stdout, os.Stderr)) }

// pwPaths are the files one invocation reads and writes.
type pwPaths struct {
	userList, userIgnore, dirsFile string
	repoTop, repoList, repoIgnore  string // empty outside a repository
}

func pwResolve() pwPaths {
	sd := stateDir()
	p := pwPaths{
		userList:   filepath.Join(sd, "private-words"),
		userIgnore: filepath.Join(sd, "private-words.ignore"),
		dirsFile:   filepath.Join(sd, "private-words.dirs"),
	}
	if common, err := pwGit("rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && common != "" {
		p.repoList = filepath.Join(common, "info", "private-words")
		p.repoIgnore = filepath.Join(common, "info", "private-words.ignore")
	}
	if top, err := pwGit("rev-parse", "--show-toplevel"); err == nil {
		p.repoTop = top
	}
	return p
}

func pwGit(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	return strings.TrimSpace(string(out)), err
}

// target picks the list a write goes to: the user list, or with --repo the repository's.
func (p pwPaths) target(repo bool) (list, ignore string, err error) {
	if !repo {
		return p.userList, p.userIgnore, nil
	}
	if p.repoList == "" {
		return "", "", fmt.Errorf("--repo: not in a git repository")
	}
	return p.repoList, p.repoIgnore, nil
}

func privateWordsRun(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		spec, _ := clispec.Lookup("private-words")
		clispec.PrintHelp(stdout, spec)
		return 0
	}
	p := pwResolve()
	switch args[0] {
	case "check":
		return pwCheck(p, args[1:], stdout, stderr)
	case "suggest":
		return pwSuggest(p, args[1:], stdout, stderr)
	case "ls":
		return pwList(p, stdout)
	case "add", "ignore":
		return pwAddIgnore(p, args[0], args[1:], stdout, stderr)
	case "hook":
		return pwHook(args[1:], stdout, stderr)
	case "ci":
		io.WriteString(stdout, pwCISnippet)
		return 0
	}
	fmt.Fprintf(stderr, "ptln private-words: unknown subcommand %q (ptln private-words --help)\n", args[0])
	return 2
}

func pwList(p pwPaths, stdout io.Writer) int {
	for _, f := range []string{p.userList, p.repoList} {
		if f == "" {
			continue
		}
		es, read, err := privatewords.LoadFiles(f)
		if err != nil {
			fmt.Fprintln(stdout, err)
			return 3
		}
		if len(read) == 0 {
			fmt.Fprintf(stdout, "%s: none\n", f)
			continue
		}
		fmt.Fprintf(stdout, "%s: %d\n", f, len(es))
		for _, e := range es {
			shown := privatewords.Mask(e.Text)
			if e.Regex {
				shown = "re:" + shown
			}
			fmt.Fprintf(stdout, "  %-28s %s\n", shown, e.Source)
		}
	}
	return 0
}

func pwAddIgnore(p pwPaths, verb string, args []string, stdout, stderr io.Writer) int {
	repo, words := false, []string{}
	for _, a := range args {
		if a == "--repo" {
			repo = true
		} else {
			words = append(words, a)
		}
	}
	if len(words) == 0 {
		fmt.Fprintf(stderr, "usage: ptln private-words %s <word>... [--repo]\n", verb)
		return 2
	}
	list, ignore, err := p.target(repo)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if verb == "add" {
		if _, err := privatewords.ParseList(strings.Join(words, "\n")); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		have := privatewords.ReadKeys(list)
		var fresh []string
		for _, w := range words {
			k, _, _ := strings.Cut(w, " #")
			if k = strings.ToLower(strings.TrimSpace(k)); !have[k] {
				have[k] = true
				fresh = append(fresh, w)
			}
		}
		if err := privatewords.Append(list, privatewords.ListHeader, fresh); err != nil {
			fmt.Fprintln(stderr, err)
			return 3
		}
		fmt.Fprintf(stdout, "added %d to %s\n", len(fresh), list)
		return 0
	}
	keys := map[string]bool{}
	for _, w := range words {
		keys[strings.ToLower(w)] = true
	}
	if err := privatewords.Append(ignore, privatewords.IgnoreHeader, words); err != nil {
		fmt.Fprintln(stderr, err)
		return 3
	}
	removed := 0
	for _, f := range []string{p.userList, p.repoList} {
		if f != "" {
			n, err := privatewords.Remove(f, keys)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 3
			}
			removed += n
		}
	}
	fmt.Fprintf(stdout, "ignored %d in %s; removed %d from your lists\n", len(words), ignore, removed)
	return 0
}

func pwHook(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "install" && args[0] != "uninstall") {
		fmt.Fprintln(stderr, "usage: ptln private-words hook install [--bin <path>] | hook uninstall")
		return 2
	}
	dir, err := pwGit("rev-parse", "--path-format=absolute", "--git-path", "hooks")
	if err != nil || dir == "" {
		fmt.Fprintln(stderr, "ptln private-words hook: not in a git repository")
		return 2
	}
	var notes []string
	if args[0] == "uninstall" {
		notes, err = privatewords.UninstallHooks(dir)
	} else {
		bin := "ptln"
		if len(args) == 3 && args[1] == "--bin" {
			bin = args[2]
		}
		notes, err = privatewords.InstallHooks(dir, bin)
		notes = append(notes, "pre-commit and commit-msg hooks in "+dir+" run `"+bin+" private-words check`")
		if hp, _ := pwGit("config", "--get", "core.hooksPath"); hp != "" {
			notes = append(notes, "core.hooksPath is set ("+hp+"), so the hooks went there; if that folder is tracked, commit them or add them to .gitignore")
		}
	}
	for _, n := range notes {
		fmt.Fprintln(stdout, n)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 3
	}
	return 0
}
