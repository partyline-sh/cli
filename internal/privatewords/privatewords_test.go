package privatewords

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Every word in these tests is made up. A real private word in a test fixture would be the leak
// this package exists to prevent.

func mustSet(t *testing.T, list string) *Set {
	t.Helper()
	es, err := ParseList(list)
	if err != nil {
		t.Fatal(err)
	}
	return NewSet(es)
}

func TestWholeWordCaseInsensitive(t *testing.T) {
	s := mustSet(t, "zorblax\nacme-secret # auto: project folders\n")
	for line, want := range map[string]int{
		"hello zorblax":                 1,
		"ZORBLAX was here":              1,
		"path/Zorblax/file":             1,
		"zorblax_config":                1,
		"zorblaxes are plural":          0, // inside a longer word
		"unzorblax":                     0,
		"zorblax2":                      0, // a digit continues the word
		"see acme-secret.md":            1,
		"acme secret":                   0, // a phrase matches as written
		"zorblax and acme-secret":       2,
		"zorblax # private-words:allow": 0,
	} {
		if got := len(s.Line("f", 1, line)); got != want {
			t.Errorf("%q: %d findings, want %d", line, got, want)
		}
	}
	if f := s.Line("f", 1, "x acme-secret")[0]; f.Source != "project folders" {
		t.Errorf("source = %q", f.Source)
	}
}

func TestRegexEntries(t *testing.T) {
	s := mustSet(t, "re:qux[0-9]+\n")
	if len(s.Line("f", 1, "id qux42 here")) != 1 || len(s.Line("f", 1, "qux only")) != 0 {
		t.Error("re: entry not matched as an expression")
	}
	if _, err := ParseList("re:([\n"); err == nil {
		t.Error("a broken expression must be an error, not a skipped line")
	}
}

func TestFindingsAreMasked(t *testing.T) {
	s := mustSet(t, "zorblax\nre:qux[0-9]+\n")
	for _, f := range append(s.Line("a.go", 3, "x Zorblax y"), s.Line("a.go", 4, "qux123")...) {
		if strings.Contains(strings.ToLower(f.String()), "zorblax") || strings.Contains(f.String(), "qux123") {
			t.Errorf("finding prints the word: %s", f)
		}
	}
	if got := s.Line("a.go", 3, "x Zorblax y")[0].String(); got != `a.go:3: private word "Z*****x" (listed)` {
		t.Errorf("got %s", got)
	}
	if Mask("ab") != "**" || Mask("abc") != "a*c" {
		t.Error("Mask")
	}
}

func TestDiffReadsOnlyAddedLines(t *testing.T) {
	s := mustSet(t, "zorblax\n")
	diff := strings.Join([]string{
		"diff --git a/a.txt b/a.txt",
		"index 1..2 100644",
		"--- a/a.txt",
		"+++ b/a.txt",
		"@@ -3 +3,2 @@",
		"-zorblax removed",
		"+clean line",
		"+zorblax added",
		"@@ -10,0 +12 @@",
		"++++ zorblax in content that looks like a header",
		"",
	}, "\n")
	got := s.Diff(diff)
	if len(got) != 2 || got[0].Line != 4 || got[1].Line != 12 || got[0].Path != "a.txt" {
		t.Fatalf("got %v", got)
	}
}

// The staged diff of a real repository: a word on an added line blocks, the same word on a line
// that was already committed does not.
func TestStagedDiffInARepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old zorblax line\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "base")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old zorblax line\nnew line\n"), 0o644)
	git("add", ".")
	s := mustSet(t, "zorblax\n")
	if got := s.Diff(git("-c", "core.quotePath=false", "diff", "--cached", "-U0", "--no-color")); len(got) != 0 {
		t.Errorf("an unchanged line was reported: %v", got)
	}
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old zorblax line\nnew line\nanother ZORBLAX\n"), 0o644)
	git("add", ".")
	if got := s.Diff(git("-c", "core.quotePath=false", "diff", "--cached", "-U0", "--no-color")); len(got) != 1 || got[0].Line != 3 {
		t.Errorf("an added line was missed: %v", got)
	}
}

func TestAppendRemoveKeepFilesPrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "private-words")
	if err := Append(p, ListHeader, []string{"zorblax # auto: test", "acme-secret"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
	if n, _ := Remove(p, map[string]bool{"zorblax": true}); n != 1 {
		t.Errorf("removed %d", n)
	}
	es, _, _ := LoadFiles(p)
	if len(es) != 1 || es[0].Text != "acme-secret" {
		t.Errorf("left %v", es)
	}
}

func fakeMachine(t *testing.T) Machine {
	home := t.TempDir()
	dev := filepath.Join(home, "dev")
	for _, d := range []string{"zorblax-client", "acme-secret", "docs", "tmp", "cat", ".hidden", "myrepo", "qwertyproj"} {
		os.MkdirAll(filepath.Join(dev, d), 0o755)
	}
	os.WriteFile(filepath.Join(dev, "qwertyproj", "secret-file-name"), nil, 0o644)
	os.MkdirAll(filepath.Join(dev, "myrepo", ".git"), 0o755)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host blorpbox *.wild\n  HostName 10.9.8.7 # reaches ordinary words\n# Host commented-out\nHost github.com\n  HostName github.com\nHost web\n"), 0o600)
	return Machine{
		Home: home, User: "fakeuser", GOOS: "darwin",
		RepoDir:  filepath.Join(dev, "myrepo"),
		SeenDirs: []string{filepath.Join(dev, "myrepo")},
		Dict:     map[string]bool{"cat": true},
		Addrs: func() ([]net.Addr, error) {
			return []net.Addr{
				&net.IPNet{IP: net.ParseIP("192.168.77.5")},
				&net.IPNet{IP: net.ParseIP("127.0.0.1")},
				&net.IPNet{IP: net.ParseIP("172.17.0.1")},
				&net.IPNet{IP: net.ParseIP("8.8.4.4")},
			}, nil
		},
		Run: func(env []string, name string, args ...string) (string, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch {
			case strings.HasSuffix(cmd, "--global --get user.name"):
				return "Quinn Zebulon\n", nil
			case strings.HasSuffix(cmd, "--global --get user.email"):
				return "quinnz@zebcorp.example\n", nil
			case strings.HasSuffix(cmd, "remote get-url origin"):
				return "git@github.com:publicorg/myrepo.git\n", nil
			case cmd == "hostname ":
				return "quinn-laptop.lan\n", nil
			case strings.HasPrefix(cmd, "scutil --get ComputerName"):
				return "Quinns Laptop\n", nil
			case strings.HasPrefix(cmd, "scutil --get LocalHostName"):
				return "MacBook-Air-2\n", nil
			case cmd == "gh auth status":
				return "github.com\n  ✓ Logged in to github.com account quinnz-gh (keyring)\n", nil
			case strings.HasPrefix(cmd, "gh auth token"):
				return "tok123\n", nil
			case strings.HasPrefix(cmd, "gh api user/orgs"):
				if len(env) != 1 || env[0] != "GH_TOKEN=tok123" {
					t.Errorf("orgs asked without the account's token: %v", env)
				}
				return "zeborg\npublicorg\n", nil
			}
			return "", os.ErrNotExist
		},
	}
}

func TestSuggestFromAFakeMachine(t *testing.T) {
	m := fakeMachine(t)
	got := map[string]string{}
	for _, c := range Suggest(m) {
		got[c.Word] = c.Source
	}
	want := map[string]string{
		"Quinn Zebulon": "git identity", "Quinn": "git identity", "Zebulon": "git identity",
		"quinnz@zebcorp.example": "git identity", "quinnz": "git identity", "zebcorp.example": "git identity", "zebcorp": "git identity",
		m.Home: "home and user", "fakeuser": "home and user",
		"quinn-laptop.lan": "host names", "quinn-laptop": "host names", "Quinns Laptop": "host names",
		"192.168.77.5": "LAN addresses",
		"blorpbox":     "ssh hosts", "10.9.8.7": "ssh hosts",
		"quinnz-gh": "GitHub", "zeborg": "GitHub",
		"zorblax-client": "project folders", "acme-secret": "project folders", "qwertyproj": "project folders",
	}
	for w, src := range want {
		if got[w] != src {
			t.Errorf("%q: source %q, want %q", w, got[w], src)
		}
	}
	for _, never := range []string{"docs", "tmp", "cat", ".hidden", "myrepo", "publicorg", "github.com", "127.0.0.1", "172.17.0.1", "8.8.4.4", "web", "secret-file-name", "ordinary", "commented-out", "MacBook-Air-2", "tok123"} {
		if _, ok := got[never]; ok {
			t.Errorf("suggested %q", never)
		}
	}
	m.Offline = true
	for _, c := range Suggest(m) {
		if c.Source == "GitHub" {
			t.Errorf("offline suggest asked GitHub: %v", c)
		}
	}
}

func TestHookScript(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fakeptln")
	run := func(binExit string) int {
		os.WriteFile(bin, []byte("#!/bin/sh\nexit "+binExit+"\n"), 0o755)
		hook := filepath.Join(dir, "pre-commit")
		os.WriteFile(hook, []byte(HookScript("pre-commit", bin)), 0o755)
		err := exec.Command("sh", hook).Run()
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		return 0
	}
	for exit, want := range map[string]int{"0": 0, "1": 1, "2": 0, "3": 0} {
		if got := run(exit); got != want {
			t.Errorf("check exit %s: hook exit %d, want %d", exit, got, want)
		}
	}
	os.Remove(bin)
	hook := filepath.Join(dir, "pre-commit")
	if err := exec.Command("sh", hook).Run(); err != nil {
		t.Errorf("a missing ptln blocked the commit: %v", err)
	}
}

func TestInstallChainsAndUninstallRestores(t *testing.T) {
	dir := t.TempDir()
	mine := "#!/bin/sh\necho mine\n"
	os.WriteFile(filepath.Join(dir, "pre-commit"), []byte(mine), 0o755)
	if _, err := InstallHooks(dir, "ptln"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pre-commit"+ChainedSuffix)); string(b) != mine {
		t.Error("the existing hook was not kept")
	}
	if _, err := InstallHooks(dir, "ptln"); err != nil { // again: an update, not a second chain
		t.Fatal(err)
	}
	if _, err := UninstallHooks(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pre-commit")); string(b) != mine {
		t.Error("the existing hook was not restored")
	}
	if _, err := os.Stat(filepath.Join(dir, "commit-msg")); !os.IsNotExist(err) {
		t.Error("commit-msg hook left behind")
	}
}
