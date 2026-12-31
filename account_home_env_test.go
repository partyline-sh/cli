package main

import (
	"path/filepath"
	"slices"
	"testing"
)

// The default configuration folder must never reach a pane as CLAUDE_CONFIG_DIR or CODEX_HOME:
// Claude Code reads ~/.claude.json only while CLAUDE_CONFIG_DIR is unset, so setting it to
// ~/.claude gives Partyline sessions a second config file with a different MCP server list.
func TestDefaultConfigFolderIsNotPassedToPanes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// A restart made from inside an older pane inherits the default; it must not be passed on.
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))

	for _, engine := range []string{"claude", "codex"} {
		key := accountEnv(engine)
		def := Spec{Argv: []string{engine}, AccountHome: filepath.Join(home, "."+engine)}
		if env := tmuxIdentityEnv(def); hasEnvKey(env, key) {
			t.Errorf("%s: default folder was passed as %s: %v", engine, key, env)
		}
		trailing := Spec{Argv: []string{"/usr/local/bin/" + engine}, AccountHome: filepath.Join(home, "."+engine) + "/"}
		if env := tmuxIdentityEnv(trailing); hasEnvKey(env, key) {
			t.Errorf("%s: default folder with a trailing slash was passed: %v", engine, env)
		}
		other := filepath.Join(home, "accounts", "work-"+engine)
		acct := Spec{Argv: []string{engine}, AccountHome: other}
		if env := tmuxIdentityEnv(acct); !slices.Contains(env, key+"="+other) {
			t.Errorf("%s: an attached account's folder was not passed: %v", engine, env)
		}
	}
}

func hasEnvKey(env []string, key string) bool {
	for _, e := range env {
		if len(e) > len(key) && e[:len(key)+1] == key+"=" {
			return true
		}
	}
	return false
}
