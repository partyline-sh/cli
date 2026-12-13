package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func init() { runningSessions = func() []runningSession { return nil } } // no test reads the real tmux server

// mcpCheckText is what `ptln boundary check` says about MCP servers in a boundary that allows none,
// with none configured, once the note about older boundaries has been said.
func mcpCheckText() string { return "\nMCP servers:\n" + mcpInsideText(nil) + mcpNotCovered }

// readBlockText is what `ptln boundary check` adds about reading from outside a boundary.
func readBlockText() string {
	var b strings.Builder
	readBlockReport(&b, os.TempDir()) // a folder with no claude project settings
	return b.String()
}

// onMac runs a test as on the system the read block was measured on.
func onMac(t *testing.T) {
	t.Helper()
	old := readBlockOS
	readBlockOS = "darwin"
	t.Cleanup(func() { readBlockOS = old })
}

// realDir is a new directory under parent, with its links resolved.
func realDir(t *testing.T, parent, name string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func open(path string) boundary {
	return boundary{Path: path, Engines: []string{"claude", "codex"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"}
}

// The measured sandbox block around the given denyRead entries (section 2 of the measurements).
func measuredSandbox(denyRead string) string {
	return `"sandbox":{"enabled":true,"failIfUnavailable":true,"allowUnsandboxedCommands":false,"filesystem":{"denyRead":[` + denyRead + `],"allowWrite":["~"]},"network":{"allowLocalBinding":true,"allowedDomains":["*"]}}`
}

// What partyline generates is byte for byte the measured form: the rule spelling, two leading
// slashes, both halves. Linux, where it was not measured, is refused from the same function.
func TestClaudeBlockIsTheMeasuredForm(t *testing.T) {
	got, err := claudeBlockSettings("darwin", "", []string{"/Users/sam/secret"})
	want := `{"permissions":{"deny":["Read(//Users/sam/secret/**)","Edit(//Users/sam/secret/**)"]},` + measuredSandbox(`"/Users/sam/secret"`) + `}`
	if err != nil || got != want {
		t.Fatalf("one boundary:\n got %s %v\nwant %s", got, err, want)
	}
	got, err = claudeBlockSettings("darwin", "", []string{"/Users/sam/secret", "/Users/sam/my work/other repo"})
	want = `{"permissions":{"deny":["Read(//Users/sam/secret/**)","Edit(//Users/sam/secret/**)","Read(//Users/sam/my work/other repo/**)","Edit(//Users/sam/my work/other repo/**)"]},` +
		measuredSandbox(`"/Users/sam/secret","/Users/sam/my work/other repo"`) + `}`
	if err != nil || got != want {
		t.Fatalf("several, with spaces:\n got %s %v\nwant %s", got, err, want)
	}
	// The builder's own settings are extended, not replaced: its three rules, Write included, stay.
	got, err = claudeBlockSettings("darwin", builderSettings, []string{"/Users/sam/secret"})
	want = `{"permissions":{"deny":["Read(~/.partyline/**)","Edit(~/.partyline/**)","Write(~/.partyline/**)","Read(//Users/sam/secret/**)","Edit(//Users/sam/secret/**)"]},` +
		measuredSandbox(`"~/.partyline","/Users/sam/secret"`) + `}`
	if err != nil || got != want {
		t.Fatalf("the builder:\n got %s %v\nwant %s", got, err, want)
	}
	// A session's hooks stay, and adding the block twice changes nothing.
	hooks := `{"hooks":{"Stop":[{"hooks":[{"command":"/opt/ptln keepgoing-hook --key k","type":"command"}]}]}}`
	once, err := claudeBlockSettings("darwin", hooks, []string{"/Users/sam/secret"})
	if err != nil || !strings.HasPrefix(once, `{"hooks":{"Stop":[{"hooks":[{"command":"/opt/ptln keepgoing-hook --key k","type":"command"}]}]},"permissions":{"deny":["Read(//Users/sam/secret/**)"`) {
		t.Fatalf("with hooks: %s %v", once, err)
	}
	if twice, err := claudeBlockSettings("darwin", once, []string{"/Users/sam/secret"}); err != nil || twice != once {
		t.Fatalf("added twice: %s %v", twice, err)
	}
	if !claudeBlockOnLinux {
		_, err := claudeBlockSettings("linux", "", []string{"/home/sam/secret"})
		if want := "the settings that keep a boundary's files from claude were measured on macOS only, so on linux claude is not started outside a boundary while one exists"; err == nil || err.Error() != want {
			t.Fatalf("linux: %v", err)
		}
	}
}

// The command line: a mode the block was measured in, written as measured, and one --settings.
func TestClaudeBlockArgv(t *testing.T) {
	paths := []string{"/Users/sam/secret"}
	block, _ := claudeBlockSettings("darwin", "", paths)
	for _, c := range []struct {
		name       string
		argv, want []string
	}{
		{"no mode named", []string{"claude"}, []string{"claude", "--settings", block, "--permission-mode", "default"}},
		{"the default mode", []string{"claude", "--permission-mode", "default"}, []string{"claude", "--permission-mode", "default", "--settings", block}},
		{"bypass, as measured", []string{"claude", "-p", "--permission-mode=bypassPermissions"}, []string{"claude", "-p", "--permission-mode=bypassPermissions", "--settings", block}},
		{"bypass by its other flag", []string{"claude", "--resume", "abc", "--dangerously-skip-permissions"}, []string{"claude", "--resume", "abc", "--permission-mode", "bypassPermissions", "--settings", block}},
		{"before the end of options", []string{"claude", "--", "a prompt"}, []string{"claude", "--settings", block, "--permission-mode", "default", "--", "a prompt"}},
		{"settings in one word", []string{"claude", "--settings={}", "--permission-mode", "default"}, []string{"claude", "--settings=" + block, "--permission-mode", "default"}},
	} {
		in := slices.Clone(c.argv)
		got, err := claudeBlockArgv("darwin", c.argv, paths)
		if err != nil || !slices.Equal(got, c.want) || !slices.Equal(c.argv, in) {
			t.Errorf("%s:\n got %q %v\nwant %q", c.name, got, err, c.want)
		}
	}
	modes := ", and the rules that keep a boundary's files from claude were measured in the modes default and bypassPermissions only"
	for _, c := range []struct {
		name string
		argv []string
		want string
	}{
		{"plan mode", []string{"claude", "--permission-mode", "plan"}, "it would start in the permission mode plan" + modes},
		{"acceptEdits", []string{"claude", "--permission-mode=acceptEdits"}, "it would start in the permission mode acceptEdits" + modes},
		{"two modes", []string{"claude", "--permission-mode", "default", "--dangerously-skip-permissions"}, "its permission mode cannot be read (it names two permission modes, default and bypassPermissions)" + modes},
		{"a mode with no value", []string{"claude", "--permission-mode"}, "its permission mode cannot be read (--permission-mode has no value)" + modes},
		{"a mode in typed settings", []string{"claude", "--settings", `{"permissions":{"defaultMode":"plan"}}`}, "its --settings names a permission mode (permissions.defaultMode); name it with --permission-mode, which partyline can read (default or bypassPermissions)"},
		{"a settings file", []string{"claude", "--settings", "mine.json"}, "its --settings names a file, so the rules that keep a boundary's files from it cannot be merged into it; give the settings as JSON on the command line"},
		{"two settings", []string{"claude", "--settings", "{}", "--settings={}"}, "it has more than one --settings, so the rules that keep a boundary's files from it cannot be merged into them"},
		{"its own sandbox", []string{"claude", "--settings", `{"sandbox":{"enabled":false}}`}, "its --settings has its own sandbox block, which is not the one the read block was measured with, so the two cannot be merged"},
		{"restricted", []string{"claude", "-p", "--restricted"}, "it is started with --restricted, which ignores settings, so the rules that keep a boundary's files from it would not apply"},
	} {
		if _, err := claudeBlockArgv("darwin", c.argv, paths); err == nil || err.Error() != c.want {
			t.Errorf("%s:\n got %v\nwant %s", c.name, err, c.want)
		}
	}
	if _, err := claudeBlockArgv("darwin", []string{"claude"}, []string{"/Users/sam/a[1]"}); err == nil || !strings.Contains(err.Error(), "a form that was not measured") {
		t.Errorf("a path with a pattern character: %v", err)
	}
}

// The acceptance test. A claude session started anywhere outside a boundary carries the deny
// rules for EVERY other boundary: its path, each linked worktree, a path with a space, and the
// resolved path of one reached through a symlink. Inside A it carries B's and not A's. With no
// boundary declared the command is the one it was given.
func TestClaudeLaunchDeniesEveryOtherBoundary(t *testing.T) {
	onMac(t)
	t.Setenv("HOME", t.TempDir())
	base := t.TempDir()
	a := realDir(t, base, "alpha")
	b := realDir(t, base, "beta work")
	tree := filepath.Join(realDir(t, base, "trees"), "beta-fix")
	for _, repo := range []string{a, b} {
		gitIn(t, repo, "init", "-q")
		gitIn(t, repo, "-c", "user.email=t@example.com", "-c", "user.name=T", "commit", "-q", "--allow-empty", "-m", "init")
	}
	gitIn(t, b, "worktree", "add", "-q", tree)
	link := filepath.Join(realDir(t, base, "links"), "beta")
	if err := os.Symlink(b, link); err != nil {
		t.Fatal(err)
	}
	outside := realDir(t, base, "elsewhere")
	memory := []string{"claude", "--settings", sessionSettings(nil)}

	// No boundary: every engine's command comes back as it went in, the same words.
	for _, argv := range [][]string{memory, {"claude", "--permission-mode", "plan"}, {"codex", "-s", "read-only"}, {"gemini"}} {
		got, cover, err := withReadBlock(Spec{Label: "x", Argv: argv, Dir: outside}, argv)
		if err != nil || cover != "" || !slices.Equal(got, argv) || &got[0] != &argv[0] {
			t.Fatalf("no boundary, %q: %q %q %v", argv, got, cover, err)
		}
	}

	declareBoundaries(t, open(a), open(link)) // B declared through the symlink
	rules := func(paths ...string) (deny, read string) {
		for _, p := range paths {
			deny += `,"Read(/` + p + `/**)","Edit(/` + p + `/**)"`
			read += `,"` + p + `"`
		}
		return deny[1:], read[1:]
	}
	settingsOf := func(sp Spec) string {
		t.Helper()
		got, cover, err := withReadBlock(sp, sp.Argv)
		if err != nil || len(got) < 5 || got[1] != "--settings" || !slices.Equal(got[len(got)-2:], []string{"--permission-mode", "default"}) {
			t.Fatalf("%+v: %q %v", sp, got, err)
		}
		if _, ok := decodeCover(cover); !ok {
			t.Fatalf("no record of what was kept from it: %q", cover)
		}
		return got[2]
	}
	hooks := strings.TrimSuffix(sessionSettings(nil), "}")

	deny, read := rules(a, b, tree, indexKept(), mcpKept())
	want := hooks + `,"permissions":{"deny":[` + deny + `]},` + measuredSandbox(read) + `}`
	if got := settingsOf(Spec{Label: "claude · notes", Argv: memory, Dir: outside}); got != want {
		t.Errorf("outside every boundary:\n got %s\nwant %s", got, want)
	}
	deny, read = rules(b, tree, indexKept(), mcpKept())
	want = hooks + `,"permissions":{"deny":[` + deny + `]},` + measuredSandbox(read) + `}`
	if got := settingsOf(Spec{Label: "claude · alpha", Argv: append(slices.Clone(memory), "--model", "acme/secure-large"), Dir: a}); got != want {
		t.Errorf("inside A:\n got %s\nwant %s", got, want)
	}
	// A mode that was not measured is refused, naming the two that were and the command that shows them.
	_, _, err := withReadBlock(Spec{Label: "claude · notes", Dir: outside}, []string{"claude", "--permission-mode", "plan"})
	wantErr := `not starting "claude · notes": it would start in the permission mode plan, and the rules that keep a boundary's files from claude were measured in the modes default and bypassPermissions only. ` + readBlockShow
	if err == nil || err.Error() != wantErr {
		t.Errorf("plan mode:\n got %v\nwant %s", err, wantErr)
	}
	// A session in a boundary's own folder is kept nothing of its own, and a shell is left alone.
	if got, _, err := withReadBlock(Spec{Dir: outside}, []string{"zsh", "-l"}); err != nil || !slices.Equal(got, []string{"zsh", "-l"}) {
		t.Errorf("a shell: %q %v", got, err)
	}
	// On Linux, where none of this was measured, the session is not started.
	readBlockOS = "linux"
	_, _, err = withReadBlock(Spec{Label: "claude · notes", Dir: outside}, memory)
	wantErr = `not starting "claude · notes": the settings that keep a boundary's files from claude were measured on macOS only, so on linux claude is not started outside a boundary while one exists. ` + readBlockShow
	if err == nil || err.Error() != wantErr {
		t.Errorf("linux:\n got %v\nwant %s", err, wantErr)
	}
}
