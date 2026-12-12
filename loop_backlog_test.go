package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// backlogEnv is a scratch home with no session identity, and two repositories to file items under.
func backlogEnv(t *testing.T) (string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	for _, k := range []string{"PARTYLINE_SESSION_KEY", "TMUX_PANE", "CODEX_THREAD_ID"} {
		t.Setenv(k, "")
	}
	pane, engine := chatAncestorPane, engineAncestor
	chatAncestorPane = func() string { return "" }
	engineAncestor = func() (int, string) { return 0, "" }
	t.Cleanup(func() { chatAncestorPane, engineAncestor = pane, engine })
	return workRepo(t), workRepo(t)
}

// workRepo is a scratch repository whose checkout is on a branch of its own, as a backlog item's
// loop needs: nothing from the backlog builds on the default branch. The path is the one git
// reports, so it compares equal to a recorded checkout.
func workRepo(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	for _, args := range [][]string{{"symbolic-ref", "HEAD", "refs/heads/main"}, {"commit", "-q", "--allow-empty", "-m", "first"}, {"checkout", "-q", "-b", "backlog-work"}} {
		if out, err := gitMem(dir, args...); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	top, err := gitMem(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err)
	}
	return top
}

// onBranch points the checkout at dir at branch, which also works before the first commit.
func onBranch(t *testing.T, dir, branch string) {
	t.Helper()
	if out, err := gitMem(dir, "symbolic-ref", "HEAD", "refs/heads/"+branch); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

// backlogSession makes this process a codex session in pane %7, as the hooks check wants one,
// working in dir, and returns it. No engine runs: the process recorded for it is the test's own.
func backlogSession(t *testing.T, dir string) loopSession {
	t.Helper()
	t.Chdir(dir)
	t.Setenv("PARTYLINE_SESSION_KEY", "session-one")
	chatAncestorPane = func() string { return "%7" }
	engineAncestor = func() (int, string) { return os.Getpid(), "codex" }
	return callingSession()
}

func backlogRun(args ...string) (string, error) {
	var out bytes.Buffer
	err := loopBacklog(args, &out)
	return out.String(), err
}

// backlogItems is what `ls --json` prints, which is what a script reads.
func backlogItems(t *testing.T, args ...string) []backlogItem {
	t.Helper()
	out, err := backlogRun(append([]string{"ls", "--json"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	var items []backlogItem
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("ls --json is not JSON: %v\n%s", err, out)
	}
	return items
}

func backlogFile(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const backlogHelperEnv = "PARTYLINE_TEST_BACKLOG_ADD"

func TestLoopBacklogStoreAndCommands(t *testing.T) {
	// A second process adding to the same backlog: the lock test below starts this binary again.
	if args := os.Getenv(backlogHelperEnv); args != "" {
		if err := loopBacklog(strings.Split(args, "\x1f"), io.Discard); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	t.Run("round trip", func(t *testing.T) {
		alpha, beta := backlogEnv(t)
		if out, err := backlogRun("ls"); err != nil || !strings.Contains(out, "nothing in the backlog") {
			t.Fatalf("empty ls: %q %v", out, err)
		}
		if _, err := os.Stat(backlogPath()); !os.IsNotExist(err) {
			t.Fatal("listing an empty backlog created its file")
		}
		brief := backlogFile(t, "brief.md", goodBrief)
		for _, args := range [][]string{
			{"add", "--title", "Export as CSV", "--idea", "tickets, for the finance team", "--repo", alpha},
			{"add", "--title", "Dark mode", "--repo", beta},
			{"add", "--title", "CSV export, written up", "--brief", brief, "--checks", "go test ./...", "--repo", alpha},
		} {
			if out, err := backlogRun(args...); err != nil || !strings.Contains(out, "bottom") {
				t.Fatalf("%v: %q %v", args, out, err)
			}
		}
		items := backlogItems(t)
		if len(items) != 3 {
			t.Fatalf("listed %d items, want 3: %+v", len(items), items)
		}
		a, _ := backlogRepo(alpha)
		mine := backlogItems(t, "--repo", alpha)
		if len(mine) != 2 || mine[0].Title != "Export as CSV" || mine[1].Title != "CSV export, written up" || mine[0].Repo != a {
			t.Fatalf("--repo did not narrow to the repository in the order added: %+v", mine)
		}
		if mine[0].Order != 1 || mine[1].Order != 2 || backlogItems(t, "--repo", beta)[0].Order != 1 {
			t.Fatalf("a new item goes to the bottom of its own repository's list: %+v", items)
		}
		idea, written := mine[0], mine[1]
		if idea.Kind != backlogIdea || idea.Idea != "tickets, for the finance team" || idea.AddedBy != "person" || idea.Added.IsZero() {
			t.Fatalf("idea item: %+v", idea)
		}
		if written.Kind != backlogBrief || len(written.Briefs) != 1 || written.Briefs[0] != goodBrief || len(written.Checks) != 1 {
			t.Fatalf("brief item: %+v", written)
		}
		text, _ := backlogRun("ls")
		for _, want := range []string{idea.ID, "idea", "brief", "Dark mode", filepath.Base(alpha)} {
			if !strings.Contains(text, want) {
				t.Errorf("ls does not show %q:\n%s", want, text)
			}
		}

		// The brief was copied: the file changing afterwards changes nothing here.
		if err := os.WriteFile(brief, []byte("rewritten after it was added"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := backlogItems(t, "--repo", alpha)[1].Briefs[0]; got != goodBrief {
			t.Fatalf("the item followed its file: %q", got)
		}

		// edit: the title, the idea's text, and an idea becoming a brief.
		if _, err := backlogRun("edit", idea.ID, "--title", "Export tickets as CSV", "--idea", "one row per ticket"); err != nil {
			t.Fatal(err)
		}
		got := backlogItems(t, "--repo", alpha)[0]
		if got.Title != "Export tickets as CSV" || got.Idea != "one row per ticket" || got.Order != 1 || got.ID != idea.ID {
			t.Fatalf("after edit: %+v", got)
		}
		if _, err := backlogRun("edit", idea.ID, "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "make test"); err != nil {
			t.Fatal(err)
		}
		got = backlogItems(t, "--repo", alpha)[0]
		if got.Kind != backlogBrief || got.Briefs[0] != goodBrief || got.Idea != "" || got.Checks[0] != "make test" || got.Order != 1 {
			t.Fatalf("an idea given a brief: %+v", got)
		}
		for _, bad := range [][]string{{"edit", "nosuch", "--title", "x"}, {"edit", idea.ID}, {"edit", idea.ID, "--title", " "}, {"rm", "nosuch"}, {"add", "--idea", "no title", "--repo", alpha},
			{"add", "--title", "both", "--idea", "x", "--brief", brief, "--repo", alpha}, {"add", "--title", "x", "--repo", t.TempDir()}, {"add", "--title", "x", "--checks", "true", "--repo", alpha}, {"shuffle"}} {
			if _, err := backlogRun(bad...); err == nil {
				t.Errorf("%v was accepted", bad)
			}
		}

		// rm takes one out and leaves the others where they were.
		if out, err := backlogRun("rm", idea.ID); err != nil || !strings.Contains(out, idea.ID) {
			t.Fatalf("rm: %q %v", out, err)
		}
		left := backlogItems(t)
		if len(left) != 2 || left[0].ID == idea.ID || left[1].ID == idea.ID {
			t.Fatalf("after rm: %+v", left)
		}
		if st, err := os.Stat(backlogPath()); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("backlog file: %v %v", st, err)
		}
	})

	t.Run("a brief is checked as a loop's is", func(t *testing.T) {
		alpha, _ := backlogEnv(t)
		bad := backlogFile(t, "half-a-brief.md", strings.Replace(goodBrief, "## Out of scope\nScheduling.\n", "", 1))
		_, err := backlogRun("add", "--title", "Half", "--brief", bad, "--repo", alpha)
		want := validateBrief(strings.Replace(goodBrief, "## Out of scope\nScheduling.\n", "", 1))
		if err == nil || want == nil || !strings.Contains(err.Error(), want.Error()) || !strings.Contains(err.Error(), "Out of scope") {
			t.Fatalf("an invalid brief must be refused with the brief check's own message: %v", err)
		}
		if _, err := backlogRun("add", "--title", "Escapes", "--brief", backlogFile(t, "esc.md", goodBrief+"\x1b[2J"), "--repo", alpha); err == nil {
			t.Fatal("a brief with control characters was accepted")
		}
		if _, err := backlogRun("add", "--title", "Check", "--brief", backlogFile(t, "ok.md", goodBrief), "--checks", "true\nrm -rf x", "--repo", alpha); err == nil {
			t.Fatal("a check with a newline was accepted")
		}
		if _, err := backlogRun("add", "--title", "Config", "--brief", backlogFile(t, "ok.md", goodBrief), "--config", backlogFile(t, "c.json", `{"reviewers":[["nosuch:acme/secure-large"]]}`), "--repo", alpha); err == nil {
			t.Fatal("a config batch start would refuse was accepted")
		}
		if n := len(backlogItems(t)); n != 0 {
			t.Fatalf("%d items stored by refused adds", n)
		}
		// Attaching an invalid brief to an idea is refused, and the idea stays an idea.
		if _, err := backlogRun("add", "--title", "Idea", "--idea", "x", "--repo", alpha); err != nil {
			t.Fatal(err)
		}
		id := backlogItems(t)[0].ID
		if _, err := backlogRun("edit", id, "--brief", bad); err == nil || !strings.Contains(err.Error(), "half-a-brief.md") {
			t.Fatalf("an invalid brief was attached: %v", err)
		}
		if it := backlogItems(t)[0]; it.Kind != backlogIdea || it.Idea != "x" {
			t.Fatalf("a refused edit changed the item: %+v", it)
		}
	})

	t.Run("a batch keeps its briefs, checks and config", func(t *testing.T) {
		alpha, _ := backlogEnv(t)
		one, two, three := batchBrief("One", "Do one."), batchBrief("Two", "Do two."), batchBrief("Three", "Do three.")
		config := backlogFile(t, "config.json", `{"reviewers":[["claude:acme/secure-large","codex"]],"failover":false}`)
		bad := backlogFile(t, "second-step.md", "# Two\n## Goal\nonly a goal\n")
		_, err := backlogRun("add", "--title", "Three steps", "--brief", backlogFile(t, "1.md", one), "--brief", bad, "--brief", backlogFile(t, "3.md", three), "--checks", "true", "--repo", alpha)
		if err == nil || !strings.Contains(err.Error(), "second-step.md") {
			t.Fatalf("one invalid brief must refuse the whole batch and name its file: %v", err)
		}
		if n := len(backlogItems(t)); n != 0 {
			t.Fatalf("a refused batch stored %d items", n)
		}
		if _, err := backlogRun("add", "--title", "Three steps", "--brief", backlogFile(t, "1.md", one), "--brief", backlogFile(t, "2.md", two), "--brief", backlogFile(t, "3.md", three),
			"--checks", "go vet ./...", "--checks", "go test ./...", "--config", config, "--repo", alpha); err != nil {
			t.Fatal(err)
		}
		it := backlogItems(t)[0]
		if it.Kind != backlogBatch || it.label() != "batch of 3" || strings.Join(it.Briefs, "|") != strings.Join([]string{one, two, three}, "|") {
			t.Fatalf("batch item: %+v", it)
		}
		if strings.Join(it.Checks, "|") != "go vet ./...|go test ./..." || it.Config == nil || it.Config.Failover || it.Config.Reviewers[0][0] != "claude:acme/secure-large" {
			t.Fatalf("batch checks and config: %+v %+v", it.Checks, it.Config)
		}
		if out, _ := backlogRun("ls"); !strings.Contains(out, "batch of 3") {
			t.Fatalf("ls: %s", out)
		}
		if _, err := backlogRun("edit", it.ID, "--brief", backlogFile(t, "x.md", one)); err == nil {
			t.Fatal("a batch's briefs were replaced by one")
		}
		if _, err := backlogRun("edit", it.ID, "--title", "Three steps, renamed"); err != nil || backlogItems(t)[0].Title != "Three steps, renamed" {
			t.Fatalf("a batch's title: %v", err)
		}
	})

	t.Run("two processes adding at once", func(t *testing.T) {
		alpha, _ := backlogEnv(t)
		const each = 12
		var cmds []*exec.Cmd
		for p := 0; p < 2; p++ {
			for i := 0; i < each; i++ {
				cmd := exec.Command(os.Args[0], "-test.run=^TestLoopBacklogStoreAndCommands$")
				cmd.Env = append(os.Environ(), backlogHelperEnv+"="+strings.Join([]string{"add", "--title", fmt.Sprintf("p%d item %d", p, i), "--repo", alpha}, "\x1f"))
				cmd.Stderr = os.Stderr
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				cmds = append(cmds, cmd)
			}
		}
		for _, cmd := range cmds {
			if err := cmd.Wait(); err != nil {
				t.Fatalf("an add lost to another: %v", err)
			}
		}
		items := backlogItems(t)
		ids, orders := map[string]bool{}, map[int]bool{}
		for _, it := range items {
			ids[it.ID], orders[it.Order] = true, true
		}
		if len(items) != 2*each || len(ids) != 2*each || len(orders) != 2*each {
			t.Fatalf("%d items, %d ids, %d places; want %d of each", len(items), len(ids), len(orders), 2*each)
		}
	})
}

// Nothing in the terminal or the command line changes the backlog's order: no command, no flag and
// no key is named for moving. Reordering belongs to the web page.
func TestLoopBacklogHasNoMoveCommandOrKey(t *testing.T) {
	alpha, _ := backlogEnv(t)
	for _, name := range []string{"move", "mv", "up", "down", "reorder", "top", "bottom"} {
		if _, err := backlogRun(name, "abc123"); err == nil || !strings.Contains(err.Error(), "unknown loop backlog command") {
			t.Errorf("`ptln loop backlog %s` exists: %v", name, err)
		}
		if _, err := backlogRun("edit", "abc123", "--"+name, "1"); err == nil || !strings.Contains(err.Error(), "unknown flag") {
			t.Errorf("`ptln loop backlog edit --%s` exists: %v", name, err)
		}
	}
	moving := regexp.MustCompile(`(?i)"(--)?(move|mv|up|down|reorder|top|bottom|shift\+up|shift\+down|ctrl\+up|ctrl\+down|K|J)"`)
	files, _ := filepath.Glob("loop*backlog*.go")
	if len(files) < 3 {
		t.Fatalf("read only %v", files)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := moving.Find(src); m != nil {
			t.Errorf("%s names a move: %s", f, m)
		}
	}
	for _, key := range backlogKeys("o older") {
		if regexp.MustCompile(`(?i)\b(move|reorder)\b`).MatchString(key) {
			t.Errorf("the Backlog column offers %q", key)
		}
	}
	// On the board, no key changes the stored order of two cards.
	for _, title := range []string{"first", "second"} {
		if _, err := backlogRun("add", "--title", title, "--repo", alpha); err != nil {
			t.Fatal(err)
		}
	}
	m := newTabModel(tabActions{rows: tabBoardRows, detail: tabDetailText, now: time.Now, backlog: tabBacklogStore()})
	m.col = tabBacklog
	m.selectCard()
	for _, key := range []string{"K", "J", "u", "m", "<", ">", "+", "-", "[", "]", "down", "K", "J", "u", "m", "<", ">", "+", "-", "[", "]"} {
		m = tabKey(m, key)
		if m.entry != nil {
			t.Fatalf("%q opened an entry", key)
		}
	}
	if items := backlogItems(t); len(items) != 2 || items[0].Title != "first" || items[1].Title != "second" || items[0].Order != 1 || items[1].Order != 2 {
		t.Fatalf("a key changed the order: %+v", items)
	}
}
