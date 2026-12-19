package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/privatewords"
)

// Made-up words only: see internal/privatewords.

func pwTestEnv(t *testing.T) (home, repo string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home, repo = t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("CI", "1") // no daily suggestion note in tests
	t.Chdir(repo)
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "t"}, {"config", "user.email", "t@example.com"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return home, repo
}

func pwRun(args ...string) (int, string, string) {
	var o, e bytes.Buffer
	code := privateWordsRun(args, &o, &e)
	return code, o.String(), e.String()
}

func TestPrivateWordsFailsClosedWithoutAList(t *testing.T) {
	pwTestEnv(t)
	os.WriteFile("m.txt", []byte("hello\n"), 0o644)
	if code, _, _ := pwRun("check", "--text", "m.txt"); code != 2 {
		t.Errorf("no list: exit %d, want 2 (fail closed)", code)
	}
	if code, _, _ := pwRun("check", "--range", "HEAD"); code != 2 {
		t.Errorf("no list, CI mode: exit %d, want 2", code)
	}
	code, _, stderr := pwRun("check", "--staged", "--hook")
	if code != 0 || !strings.Contains(stderr, "suggest --write") {
		t.Errorf("no list in a hook: exit %d %q; want 0 and how to create one", code, stderr)
	}
}

func TestPrivateWordsCheckModes(t *testing.T) {
	_, repo := pwTestEnv(t)
	if code, _, _ := pwRun("add", "zorblax", "re:acme-[0-9]+"); code != 0 {
		t.Fatal("add failed")
	}
	os.WriteFile("msg.txt", []byte("Fix the thing\n\nfor ZORBLAX\n"), 0o644)
	code, out, _ := pwRun("check", "--text", "msg.txt")
	if code != 1 || !strings.Contains(out, "msg.txt:3") || strings.Contains(strings.ToLower(out), "zorblax") {
		t.Errorf("--text: exit %d, %q", code, out)
	}
	os.WriteFile("a.txt", []byte("clean\n"), 0o644)
	exec.Command("git", "add", "a.txt").Run()
	if code, _, _ := pwRun("check", "--staged"); code != 0 {
		t.Errorf("clean staged change: exit %d", code)
	}
	os.WriteFile("acme-42.txt", []byte("clean\n"), 0o644)
	exec.Command("git", "add", "acme-42.txt").Run()
	code, out, _ = pwRun("check", "--staged")
	if code != 1 || !strings.Contains(out, "(file name)") {
		t.Errorf("a new file named with a pattern: exit %d %q", code, out)
	}
	exec.Command("git", "commit", "-qm", "x").Run()
	if code, out, _ := pwRun("check", "--tree", repo); code != 1 || !strings.Contains(out, "a*****2") {
		t.Errorf("--tree: exit %d %q", code, out)
	}
	code, out, _ = pwRun("ls")
	if code != 0 || strings.Contains(out, "zorblax") || !strings.Contains(out, "z*****x") {
		t.Errorf("ls must mask: %q", out)
	}
}

func TestPrivateWordsIgnoreHonouredBySuggest(t *testing.T) {
	home, _ := pwTestEnv(t)
	os.MkdirAll(filepath.Join(home, "dev", "zorblax-client"), 0o755)
	os.MkdirAll(filepath.Join(home, "dev", "acme-secret"), 0o755)
	p := pwResolve()
	m := pwMachine(p, true, []string{filepath.Join(home, "dev")})
	m.Run, m.Addrs = nil, nil // nothing from the real machine
	words := func() string {
		var ws []string
		for _, c := range pwNewCandidates(p, m) {
			ws = append(ws, c.Word)
		}
		return strings.Join(ws, ",")
	}
	if w := words(); !strings.Contains(w, "zorblax-client") || !strings.Contains(w, "acme-secret") {
		t.Fatalf("got %s", w)
	}
	if err := privatewords.Append(p.userList, privatewords.ListHeader, []string{"acme-secret # auto: project folders"}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := pwRun("ignore", "zorblax-client", "acme-secret"); code != 0 {
		t.Fatal("ignore failed")
	}
	if w := words(); strings.Contains(w, "zorblax-client") || strings.Contains(w, "acme-secret") {
		t.Errorf("an ignored word came back: %s", w)
	}
	if es, _, _ := privatewords.LoadFiles(p.userList); len(es) != 0 {
		t.Errorf("ignore left it on the list: %d", len(es))
	}
}

// A file whose NAME must keep a listed word for now is skipped by --tree when a tracked
// .private-words-skip names it, and by nothing else: the same file still fails --staged.
func TestPrivateWordsTreeSkipFile(t *testing.T) {
	_, repo := pwTestEnv(t)
	if code, _, _ := pwRun("add", "zorblax"); code != 0 {
		t.Fatal("add failed")
	}
	os.MkdirAll("deploy/zorblax-relay", 0o755)
	os.WriteFile("deploy/zorblax-relay/start.sh", []byte("zorblax\n"), 0o644)
	os.WriteFile("zorblax.yaml", []byte("x: 1\n"), 0o644)
	os.WriteFile("other.txt", []byte("clean\n"), 0o644)
	exec.Command("git", "add", "-A").Run()
	if code, out, _ := pwRun("check", "--tree", repo); code != 1 || strings.Count(out, "\n") != 3 {
		t.Fatalf("without a skip file: exit %d %q", code, out)
	}
	os.WriteFile(".private-words-skip", []byte("# why\ndeploy/*-relay/*\nz??????.yaml\n"), 0o644)
	exec.Command("git", "add", "-A").Run()
	if code, out, _ := pwRun("check", "--tree", repo); code != 0 {
		t.Errorf("skipped paths still reported: exit %d %q", code, out)
	}
	if code, _, _ := pwRun("check", "--staged"); code != 1 {
		t.Errorf("--staged must not read the skip file: exit %d", code)
	}
	os.WriteFile("other.txt", []byte("zorblax\n"), 0o644)
	if code, out, _ := pwRun("check", "--tree", repo); code != 1 || !strings.Contains(out, "other.txt:1") {
		t.Errorf("a path the skip file does not name must still be checked: exit %d %q", code, out)
	}
}

// The job `ptln private-words ci` prints checks the whole tree as well as the change.
func TestPrivateWordsCISnippetChecksTheTree(t *testing.T) {
	code, out, _ := pwRun("ci")
	if code != 0 || !strings.Contains(out, "private-words check --tree --list \"$list\" || rc=1") || !strings.Contains(out, "check --range") {
		t.Errorf("ci snippet: exit %d\n%s", code, out)
	}
	if strings.Index(out, "check --tree") > strings.Index(out, "rm -f \"$list\"") {
		t.Error("the tree check runs after the list is removed")
	}
}
