package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"partyline.sh/partyline/internal/privatewords"
)

func pwSuggest(p pwPaths, args []string, stdout, stderr io.Writer) int {
	write, explain, repo, offline := false, false, false, false
	var dirs []string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--write":
			write = true
		case "--explain":
			explain = true
		case "--repo":
			repo = true
		case "--offline":
			offline = true
		case "--dirs":
			if i+1 < len(args) {
				i++
				dirs = append(dirs, strings.Split(args[i], ",")...)
			}
		default:
			fmt.Fprintf(stderr, "ptln private-words suggest: unknown argument %q\n", args[i])
			return 2
		}
	}
	list, _, err := p.target(repo)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	fresh := pwNewCandidates(p, pwMachine(p, offline, dirs))
	if len(fresh) == 0 {
		fmt.Fprintln(stdout, "no new suggestions: everything found is already listed or ignored")
		return 0
	}
	group := ""
	for _, c := range fresh {
		if c.Source != group {
			group = c.Source
			fmt.Fprintln(stdout, group)
		}
		if explain {
			fmt.Fprintf(stdout, "  %-32s %s\n", c.Word, c.Why)
		} else {
			fmt.Fprintf(stdout, "  %s\n", c.Word)
		}
	}
	if !write {
		fmt.Fprintf(stdout, "\n%d suggestion(s). Add them to %s with --write; reject one for good with `ptln private-words ignore <word>`.\n", len(fresh), list)
		return 0
	}
	lines := make([]string, 0, len(fresh))
	for _, c := range fresh {
		lines = append(lines, c.Word+" # auto: "+c.Source)
	}
	if err := privatewords.Append(list, privatewords.ListHeader, lines); err != nil {
		fmt.Fprintln(stderr, err)
		return 3
	}
	fmt.Fprintf(stdout, "\nadded %d to %s. Delete any that are wrong with `ptln private-words ignore <word>`.\n", len(fresh), list)
	return 0
}

// pwNewCandidates: what suggest finds that no list holds and no ignore file rejects.
func pwNewCandidates(p pwPaths, m privatewords.Machine) []privatewords.Candidate {
	known := map[string]bool{}
	for _, f := range []string{p.userList, p.repoList, p.userIgnore, p.repoIgnore} {
		if f != "" {
			for k := range privatewords.ReadKeys(f) {
				known[k] = true
			}
		}
	}
	var out []privatewords.Candidate
	for _, c := range privatewords.Suggest(m) {
		if !known[strings.ToLower(c.Word)] {
			out = append(out, c)
		}
	}
	return out
}

func pwMachine(p pwPaths, offline bool, dirs []string) privatewords.Machine {
	home, _ := os.UserHomeDir()
	if len(dirs) == 0 {
		if b, err := os.ReadFile(p.dirsFile); err == nil {
			dirs = strings.Fields(string(b))
		}
	}
	for i, d := range dirs {
		if strings.HasPrefix(d, "~/") {
			dirs[i] = filepath.Join(home, d[2:])
		}
	}
	return privatewords.Machine{
		Home: home, User: os.Getenv("USER"), GOOS: runtime.GOOS,
		Run: pwRunQuiet, Addrs: net.InterfaceAddrs,
		RepoDir: p.repoTop, CodeDirs: dirs, SeenDirs: pwSeenDirs(),
		Offline: offline, Dict: privatewords.LoadDict("/usr/share/dict/words"),
	}
}

// pwRunQuiet runs a probe with a time limit. Nothing it reads is printed.
func pwRunQuiet(env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	if name == "gh" && len(args) > 1 && args[1] == "status" {
		out, err := cmd.CombinedOutput() // older gh writes the status to standard error
		return string(out), err
	}
	out, err := cmd.Output()
	return string(out), err
}

// pwSeenDirs: the directories sessions ran in, from the session scan cache.
func pwSeenDirs() []string {
	b, err := os.ReadFile(scanIndexPath())
	if err != nil {
		return nil
	}
	var idx map[string]scanEntry
	if json.Unmarshal(b, &idx) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range idx {
		if e.Cwd != "" && !seen[e.Cwd] {
			seen[e.Cwd] = true
			out = append(out, e.Cwd)
		}
	}
	return out
}

// pwDailyNote: at most once a day, from the pre-commit hook, say when suggest would find
// something new. Offline sources only, never blocking, never naming the words.
func pwDailyNote(p pwPaths, stderr io.Writer) {
	if os.Getenv("CI") != "" {
		return
	}
	stamp := filepath.Join(filepath.Dir(p.userList), "private-words.suggested")
	if st, err := os.Stat(stamp); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
		return
	}
	_ = os.WriteFile(stamp, nil, 0o600)
	_ = os.Chtimes(stamp, time.Now(), time.Now())
	if n := len(pwNewCandidates(p, pwMachine(p, true, nil))); n > 0 {
		fmt.Fprintf(stderr, "private-words: %d new suggestion(s) for your list; review them with `ptln private-words suggest --explain`\n", n)
	}
}

// pwCISnippet is a GitHub Actions job that checks a pull request, and then every tracked file,
// against a list kept in a repository secret. Fails closed when the secret is missing.
const pwCISnippet = `  # Needs a repository secret PRIVATE_WORDS holding your list (ptln private-words ls shows where
  # it is): gh secret set PRIVATE_WORDS < ~/.partyline/private-words
  private-words:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - name: install ptln
        run: curl -fsSL https://partyline.sh/install.sh | sh
      - name: no private words in this change
        env:
          PRIVATE_WORDS: ${{ secrets.PRIVATE_WORDS }}
          BASE: ${{ github.event.pull_request.base.sha || github.event.before }}
          HEAD_SHA: ${{ github.event.pull_request.head.sha || github.sha }}
          PR_TITLE: ${{ github.event.pull_request.title }}
          PR_BODY: ${{ github.event.pull_request.body }}
        run: |
          set -eu
          if [ -z "${PRIVATE_WORDS:-}" ]; then
            echo "::error::the PRIVATE_WORDS secret is not set, so this check cannot pass"; exit 1
          fi
          umask 077
          list="$RUNNER_TEMP/private-words"
          printf '%s\n' "$PRIVATE_WORDS" > "$list"
          case "$BASE" in ""|0000000000000000000000000000000000000000) BASE="$HEAD_SHA~1" ;; esac
          rc=0
          ptln private-words check --range "$BASE" --list "$list" || rc=1
          git log --format=%B "$BASE..$HEAD_SHA" | ptln private-words check --text - --list "$list" || rc=1
          printf '%s\n%s\n' "${PR_TITLE:-}" "${PR_BODY:-}" | ptln private-words check --text - --list "$list" || rc=1
          # Every tracked file too, so a name cannot stay in the tree whatever route it took in.
          ptln private-words check --tree --list "$list" || rc=1
          rm -f "$list"
          exit $rc
`
