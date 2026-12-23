package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The person's codex config.toml was measured only with sandbox_mode workspace-write or
// read-only. While a boundary exists, a codex started outside it is refused when that file turns
// the sandbox off or has permissions of its own; the account's own home is the one read. With
// nothing of that kind the profile is added as before.
func TestCodexConfigThatCouldDefeatTheProfileRefuses(t *testing.T) {
	repo, _, outside := blockFixture(t)
	profile := profileB(`"`+repo+`"="deny","`+indexKept()+`"="deny","`+mcpKept()+`"="deny"`, tempAndSlashTmp)
	own := filepath.Join(os.Getenv("HOME"), ".codex")
	account := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	write := func(home, text string) {
		t.Helper()
		if err := os.MkdirAll(home, 0o700); err != nil || os.WriteFile(filepath.Join(home, "config.toml"), []byte(text), 0o600) != nil {
			t.Fatal(err)
		}
	}
	launch := func(home string) ([]string, error) {
		got, _, err := withReadBlock(Spec{Label: "codex · notes", Dir: outside, AccountHome: home}, []string{"codex"})
		return got, err
	}
	for _, c := range []struct{ text, says string }{
		{"sandbox_mode = \"danger-full-access\"\n", `sets sandbox_mode = "danger-full-access"`},
		{"[profiles.work]\nsandbox_mode = 'danger-full-access'\n", `sets sandbox_mode = "danger-full-access"`},
		{"default_permissions = \"mine\"\n", "has permissions of its own (default_permissions ="},
		{"[permissions.partyline_boundary_rw]\n", "has permissions of its own ([permissions."},
		{"[permissions.mine.filesystem]\n\":root\" = \"write\"\n", "has permissions of its own ([permissions."},
		{"permissions.mine.network = { enabled = true }\n", "has permissions of its own (permissions."},
	} {
		write(own, c.text)
		if got, err := launch(""); got != nil || err == nil || !strings.Contains(err.Error(), filepath.Join(own, "config.toml")+" "+c.says) || !strings.Contains(err.Error(), "Change that file, or remove the boundary") {
			t.Errorf("%q: %q %v", c.text, got, err)
		}
		if _, err := launch(account); err != nil { // another account's home is the one read for it
			t.Errorf("%q in the person's own home refused an account with its own: %v", c.text, err)
		}
	}
	write(own, "model = \"acme/secure-large\"\nsandbox_mode = \"workspace-write\"\n")
	if got, err := launch(""); err != nil || !slices.Equal(got, append([]string{"codex"}, profile...)) {
		t.Errorf("a measured config: %q %v", got, err)
	}
	write(account, "sandbox_mode = \"danger-full-access\"\n")
	if _, err := launch(account); err == nil || !strings.Contains(err.Error(), filepath.Join(account, "config.toml")) {
		t.Errorf("the account's own config was not read: %v", err)
	}
	t.Setenv("CODEX_HOME", account) // $CODEX_HOME is the person's own home when set
	if _, err := launch(""); err == nil || !strings.Contains(err.Error(), filepath.Join(account, "config.toml")) {
		t.Errorf("CODEX_HOME was not read: %v", err)
	}

	// With no boundary the config is not read and the command is what it was.
	declareBoundaries(t)
	if got, _, err := withReadBlock(Spec{Dir: outside}, []string{"codex"}); err != nil || !slices.Equal(got, []string{"codex"}) {
		t.Errorf("no boundary: %q %v", got, err)
	}
}

// What else could switch the profile off or replace it, in every spelling, and an image inside
// a boundary, which codex reads itself.
func TestCodexRefusesFeatureAndProfileOverrides(t *testing.T) {
	repo, _, outside := blockFixture(t)
	for _, c := range []struct {
		argv []string
		word string
	}{
		{[]string{"codex", "-c", "profile=work"}, "config override profile"},
		{[]string{"codex", "-cprofile=work"}, "config override profile"},
		{[]string{"codex", "--config", "profile=work"}, "config override profile"},
		{[]string{"codex", "--config=profile=work"}, "config override profile"},
		{[]string{"codex", "--enable", "some_feature"}, "--enable"},
		{[]string{"codex", "--enable=some_feature"}, "--enable"},
		{[]string{"codex", "--disable", "some_feature"}, "--disable"},
		{[]string{"codex", "--disable=some_feature"}, "--disable"},
		{[]string{"codex", "-c", "features.some_feature=true"}, "config override features.some_feature"},
		{[]string{"codex", "--config=features.some_feature=false"}, "config override features.some_feature"},
		{[]string{"codex", "-c", "features={x=true}"}, "config override features"},
		{[]string{"codex", "-c", `sandbox_permissions=["disk-full-read-access"]`}, "config override sandbox_permissions"},
		{[]string{"codex", "--config", `sandbox_permissions=["disk-full-read-access"]`}, "config override sandbox_permissions"},
	} {
		if got, _, err := withReadBlock(Spec{Label: "codex · notes", Dir: outside}, c.argv); got != nil || err == nil || !strings.Contains(err.Error(), "its command has "+c.word+", which would switch off") {
			t.Errorf("%q: %q %v", c.argv, got, err)
		}
	}
	image := filepath.Join(repo, "diagram.png")
	elsewhere := filepath.Join(outside, "photo.png")
	for _, argv := range [][]string{
		{"codex", "-i", image},
		{"codex", "-i" + image},
		{"codex", "--image", image},
		{"codex", "--image=" + image},
		{"codex", "--image", elsewhere + "," + image},
		{"codex", "-i", elsewhere, image, "--search"},
	} {
		if got, _, err := withReadBlock(Spec{Label: "codex · notes", Dir: outside}, argv); got != nil || err == nil || !strings.Contains(err.Error(), "its command attaches "+image+", which lies in "+repo) {
			t.Errorf("%q: %q %v", argv, got, err)
		}
	}
	if got, _, err := withReadBlock(Spec{Dir: outside}, []string{"codex", "-i", elsewhere}); err != nil || got == nil {
		t.Errorf("an image outside every boundary: %q %v", got, err)
	}
}
