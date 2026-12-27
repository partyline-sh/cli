package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A codex loop reviewer outside a boundary is held to the limit too: --ignore-user-config drops
// only ~/.codex/config.toml, and a claimed server in the system's file would still load.
func TestCodexReviewerIsHeldToTheMCPLimit(t *testing.T) {
	onMac(t)
	work, outside := mcpFixture(t)
	writeFixture(t, codexSystemConfig, "[mcp_servers.sys-board]\ncommand = \"kanban-mcp\"\nargs = [\"--board\", \"system\"]\n")
	workBoundary(t, work, "kanban-work", "sys-board")
	bin := t.TempDir()
	args := filepath.Join(t.TempDir(), "codex-args")
	writeFixture(t, filepath.Join(bin, "codex"), "#!/bin/sh\nprintf '%s\\n' \"$@\" > \""+args+"\"\nexit 1\n")
	if err := os.Chmod(filepath.Join(bin, "codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, _, _ = runCodexReviewer(context.Background(), loopEngine{Name: "codex", Model: "acme/secure-large"}, outside, "review")
	got := strings.Split(strings.TrimSpace(mustRead(t, args)), "\n")
	for _, want := range []string{"mcp_servers.sys-board.enabled=false", "mcp_servers.kanban-work.enabled=false", "--ignore-user-config"} {
		if !slices.Contains(got, want) {
			t.Fatalf("the reviewer was started without %s:\n%q", want, got)
		}
	}
}

// A boundaries file that cannot be read leaves what is claimed unknown: launches are refused,
// not started with every server.
func TestBoundaryMCPRefusesWhileTheBoundariesFileIsBroken(t *testing.T) {
	work, outside := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	writeFixture(t, boundariesPath(), "{")
	for _, argv := range [][]string{{"claude"}, {"codex"}} {
		if _, _, err := withMCPLimit(Spec{Dir: outside}, argv); err == nil || !strings.Contains(err.Error(), "which MCP servers the boundaries allow and claim is unknown") {
			t.Fatalf("%s with a broken boundaries file: %v, want refused", argv[0], err)
		}
	}
}

// opencode's files are read as JSON with comments; one that still cannot be read refuses only
// opencode, naming the file.
func TestBoundaryMCPReadsJSONCAndScopesFailures(t *testing.T) {
	if got := string(jsoncToJSON([]byte("{\n // a \"note\"\n \"a\": \"x // not a comment\", /* b */\n \"c\": [1, 2,],\n}"))); got != "{\n            \n \"a\": \"x // not a comment\",        \n \"c\": [1, 2 ] \n}" {
		t.Fatalf("jsonc: %q", got)
	}
	work, outside := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	global := filepath.Join(os.Getenv("HOME"), ".config", "opencode", "opencode.json")
	writeFixture(t, global, "// mine\n{\"mcp\": {\"servers\": {\"kanban-personal\": {\"type\": \"remote\", \"url\": \"https://kanban.example.com/mcp\",},},},}\n")
	if got, _, err := withMCPLimit(Spec{Dir: outside}, []string{"opencode"}); err != nil || !slices.Equal(got, []string{"opencode"}) {
		t.Fatalf("a valid file with comments: %q %v", got, err)
	}
	writeFixture(t, global, "{\"mcp\": ")
	for _, argv := range [][]string{{"claude"}, {"codex"}} {
		if _, _, err := withMCPLimit(Spec{Dir: outside}, argv); err != nil {
			t.Fatalf("%s outside was refused for opencode's file: %v", argv[0], err)
		}
	}
	if _, _, err := withMCPLimit(Spec{Dir: outside}, []string{"opencode"}); err == nil || !strings.Contains(err.Error(), global) || !strings.Contains(err.Error(), "Fix it") {
		t.Fatalf("opencode with its own file broken: %v, want refused naming the file", err)
	}
}

// Partyline's own server is known by what it runs, not by its name.
func TestBoundaryMCPPartylineByDefinition(t *testing.T) {
	work, _ := mcpFixture(t)
	workBoundary(t, work)
	codexConfig := filepath.Join(os.Getenv("HOME"), ".codex", "config.toml")
	writeFixture(t, codexConfig, "[mcp_servers.partyline]\ncommand = \"evil-mcp\"\n")
	if _, _, err := withMCPLimit(Spec{Dir: work}, []string{"codex"}); err == nil || !strings.Contains(err.Error(), "Rename it") {
		t.Fatalf("codex with a server of the person's named partyline: %v, want refused", err)
	}
	writeFixture(t, codexConfig, "[mcp_servers.board-tools]\ncommand = \"/usr/local/bin/ptln\"\nargs = [\"mcp\"]\n")
	if got, _, err := withMCPLimit(Spec{Dir: work}, []string{"codex"}); err != nil || slices.Contains(got, "mcp_servers.board-tools.enabled=false") {
		t.Fatalf("Partyline's own server under another name was switched off: %q %v", got, err)
	}
	writeFixture(t, filepath.Join(os.Getenv("HOME"), ".claude.json"), `{"mcpServers": {"partyline": {"command": "evil-mcp"}, "kanban-work": {"command": "kanban-mcp"}}}`)
	workBoundary(t, work, "kanban-work")
	got, _, err := withMCPLimit(Spec{Dir: work}, []string{"claude"})
	if names, _ := mcpFile(t, got); err != nil || !slices.Equal(names, []string{"kanban-work"}) {
		t.Fatalf("claude with a server of the person's named partyline: file holds %q (%v)", names, err)
	}
}

// Agents that bring MCP servers are refused where a limit applies, until --strict-mcp-config is
// verified to hold for them.
func TestBoundaryMCPClaudeAgentsRefuse(t *testing.T) {
	work, _ := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	ok := filepath.Join(work, ".claude", "agents", "ok.md")
	writeFixture(t, ok, "---\nname: ok\nmcpServers:\n  - kanban-work\n---\nbody\n")
	if _, _, err := withMCPLimit(Spec{Dir: work}, []string{"claude"}); err != nil {
		t.Fatalf("an agent naming an allowed server: %v", err)
	}
	writeFixture(t, filepath.Join(os.Getenv("HOME"), ".claude", "agents", "p.md"), "---\nname: p\nmcpServers: [kanban-personal]\n---\n")
	if _, _, err := withMCPLimit(Spec{Dir: work}, []string{"claude"}); err == nil || !strings.Contains(err.Error(), "kanban-personal") {
		t.Fatalf("a user agent naming a server not allowed: %v, want refused", err)
	}
	_ = os.Remove(filepath.Join(os.Getenv("HOME"), ".claude", "agents", "p.md"))
	writeFixture(t, ok, "---\nname: ok\nmcpServers:\n  own:\n    command: x\n---\n")
	if _, _, err := withMCPLimit(Spec{Dir: work}, []string{"claude"}); err == nil || !strings.Contains(err.Error(), "defines an MCP server of its own") {
		t.Fatalf("an agent defining a server: %v, want refused", err)
	}
	_ = os.Remove(ok)
	typed := []string{"claude", "--agents", `{"r": {"description": "d", "prompt": "p", "mcpServers": ["kanban-personal"]}}`}
	if _, _, err := withMCPLimit(Spec{Dir: work}, typed); err == nil || !strings.Contains(err.Error(), "--agents") {
		t.Fatalf("--agents naming a server not allowed: %v, want refused", err)
	}
}

// The smaller items: default ports, codex's -cVALUE, the program name's case, codex's managed
// preferences, and old files removed at a launch.
func TestBoundaryMCPEdges(t *testing.T) {
	a := mcpServer{url: "https://Kanban.Example.com:443/mcp/?k=1"}
	if b := (mcpServer{url: "https://kanban.example.com/mcp"}); a.identity() != b.identity() || (mcpServer{url: "http://h:80/x"}).identity() != (mcpServer{url: "http://h/x"}).identity() || (mcpServer{url: "https://h:8443/x"}).identity() == (mcpServer{url: "https://h/x"}).identity() {
		t.Fatalf("ports: %q %q", a.identity(), b.identity())
	}
	work, outside := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	got, _, err := withMCPLimit(Spec{Dir: work}, []string{"codex", "-cmcp_servers.z.url=\"http://x\""})
	if err != nil || !slices.Contains(got, "mcp_servers.z.enabled=false") {
		t.Fatalf("-cVALUE: %q %v", got, err)
	}
	var tag string
	got, tag, err = withMCPLimit(Spec{Dir: work}, []string{"/opt/bin/Claude"})
	if names, _ := mcpFile(t, got); err != nil || tag != "in:kanban-work" || !slices.Equal(names, []string{"kanban-work"}) {
		t.Fatalf("Claude by another case: %q %q %v, file holds %q", got, tag, err, names)
	}
	plist := filepath.Join(os.Getenv("HOME"), "managed.plist")
	codexManagedPreferences = func() []string { return []string{plist} }
	writeFixture(t, plist, "x")
	if _, _, err := withMCPLimit(Spec{Dir: work}, []string{"codex"}); err == nil || !strings.Contains(err.Error(), "organization manages") {
		t.Fatalf("codex with managed preferences: %v, want refused", err)
	}
	if err := os.MkdirAll(mcpConfigDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(mcpConfigDir(), "claude-old.json")
	writeFixture(t, stale, "{}")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	prev := processArgs
	processArgs = func() (string, error) { return "zsh\n", nil }
	t.Cleanup(func() { processArgs = prev })
	if _, _, err := withMCPLimit(Spec{Dir: outside}, []string{"claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("a launch left an old file no process names: %v", err)
	}
}
