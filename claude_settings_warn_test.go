package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `ptln boundary check` names each of the person's own claude settings files, user, project and
// managed, that has a setting which can weaken the read block, and changes none of them.
func TestBoundaryCheckWarnsAboutClaudeSettingsThatWeakenTheBlock(t *testing.T) {
	repo, _, outside := blockFixture(t)
	user := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", user)
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	was := claudeManagedSettings
	claudeManagedSettings = func() string { return managed }
	t.Cleanup(func() { claudeManagedSettings = was })
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil || os.WriteFile(path, []byte(text), 0o600) != nil {
			t.Fatal(err)
		}
	}
	check := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := boundaryCheck([]string{outside}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := check(); strings.Contains(got, "settings files are not rewritten") {
		t.Fatalf("a warning with no settings:\n%s", got)
	}
	project := filepath.Join(outside, ".claude", "settings.json")
	files := map[string]string{
		filepath.Join(user, "settings.json"):       `{"sandbox":{"excludedCommands":["docker"]}}`,
		filepath.Join(user, "settings.local.json"): `{"sandbox":{"filesystem":{"allowRead":["/opt/data"]}}}`,
		project: `{"permissions":{"additionalDirectories":["../shared"],"allow":["Read(/` + repo + `/**)","Bash(make:*)"]}}`,
		managed: `{"permissions":{"allow":["Edit(` + repo + `/notes.md)"]}}`,
	}
	for path, text := range files {
		write(path, text)
	}
	before := map[string]string{}
	for path := range files {
		b, _ := os.ReadFile(path)
		before[path] = string(b)
	}
	got := check()
	for _, want := range []string{
		"Your own claude settings files are not rewritten, and these can weaken the block for a claude started in " + outside + ":",
		filepath.Join(user, "settings.json") + " sets sandbox.excludedCommands (docker)",
		filepath.Join(user, "settings.local.json") + " sets sandbox.filesystem.allowRead (/opt/data)",
		project + " sets permissions.additionalDirectories (../shared)",
		project + " has the allow rule Read(/" + repo + "/**), which names a path inside a boundary",
		managed + " has the allow rule Edit(" + repo + "/notes.md), which names a path inside a boundary",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Bash(make:*)") {
		t.Errorf("an allow rule that names no boundary path was reported:\n%s", got)
	}
	for path, text := range before {
		if b, _ := os.ReadFile(path); string(b) != text {
			t.Errorf("%s was changed", path)
		}
	}
	write(project, "{not json")
	if got := check(); !strings.Contains(got, project+" cannot be read as JSON") {
		t.Errorf("an unreadable settings file was not named:\n%s", got)
	}
}
