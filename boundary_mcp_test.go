package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// mcpSecret is in every fixture definition that carries a credential; it must never reach an
// argv, an output or an error.
const mcpSecret = "tok-SECRET"

// mcpFixture is a scratch HOME with claude, codex and opencode configured with two boards and a
// copy of the work board under another name, a work folder and a folder outside it. No boundary
// is declared yet.
func mcpFixture(t *testing.T) (work, outside string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	prev, prevCodex, prevSystem := claudeManagedMCP, codexManagedPreferences, codexSystemConfig
	claudeManagedMCP = func() string { return filepath.Join(home, "no-managed-mcp.json") }
	codexManagedPreferences = func() []string { return []string{filepath.Join(home, "no-managed-codex.plist")} }
	prevManaged := codexManagedConfig
	codexSystemConfig, codexManagedConfig = filepath.Join(home, "etc-codex-config.toml"), filepath.Join(home, "etc-codex-managed.toml")
	t.Cleanup(func() {
		claudeManagedMCP, codexManagedPreferences, codexSystemConfig, codexManagedConfig = prev, prevCodex, prevSystem, prevManaged
	})
	work, outside = realDir(t, home, "work"), realDir(t, home, "elsewhere")
	writeFixture(t, filepath.Join(home, ".claude.json"), `{
  "mcpServers": {
    "kanban-work": {"command": "kanban-mcp", "args": ["--board", "work"], "env": {"KANBAN_TOKEN": "`+mcpSecret+`-1"}},
    "kanban-personal": {"type": "http", "url": "https://kanban.example.com/mcp?board=personal", "headers": {"Authorization": "Bearer `+mcpSecret+`-2"}},
    "docs": {"command": "docs-mcp"}
  },
  "projects": {"`+outside+`": {"mcpServers": {"board-copy": {"command": "kanban-mcp", "args": ["--board", "work"]}}}}
}`)
	writeFixture(t, filepath.Join(home, ".codex", "config.toml"), `model = "x"
[mcp_servers.kanban-work]
command = "kanban-mcp"
args = ["--board", "work"]
env = { KANBAN_TOKEN = "`+mcpSecret+`-3" }

[mcp_servers.kanban-personal]
url = "https://kanban.example.com/mcp"
http_headers = { Authorization = "Bearer `+mcpSecret+`-4" }
`)
	writeFixture(t, filepath.Join(home, ".config", "opencode", "opencode.json"), `{"mcp": {"servers": {"kanban-personal": {"type": "remote", "url": "https://kanban.example.com/mcp"}}}}`)
	return work, outside
}

func writeFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// workBoundary declares work as a boundary allowing the given servers.
func workBoundary(t *testing.T, work string, allowed ...string) {
	t.Helper()
	b := boundary{Path: work, Engines: []string{"claude", "codex", "opencode", "gemini"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large", MCP: allowed}
	declareBoundaries(t, b)
}

// mcpFile is the servers in the file a claude argv names with --mcp-config, and the file.
func mcpFile(t *testing.T, argv []string) (names []string, path string) {
	t.Helper()
	i := slices.Index(argv, "--mcp-config")
	if i < 0 {
		return nil, ""
	}
	path = argv[i+1]
	if !mcpConfigOurs(path) {
		t.Fatalf("--mcp-config names %s, not a file in %s", path, mcpConfigDir())
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file is not 0600: %v %v", info, err)
	}
	if dir, _ := os.Stat(mcpConfigDir()); dir.Mode().Perm() != 0o700 {
		t.Fatalf("its folder is %v, not 0700", dir.Mode().Perm())
	}
	var doc struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for name := range doc.MCPServers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, path
}

func noSecret(t *testing.T, what string, words ...string) {
	t.Helper()
	if text := strings.Join(words, " "); strings.Contains(text, mcpSecret) {
		t.Fatalf("%s carries a credential from the fixture: %s", what, text)
	}
}

// Claude: no boundary, no change; inside, only what the boundary allows; outside, every server
// but the claimed one and its copy. Partyline's own is added to the same flag in the pane.
func TestBoundaryMCPLimitsClaude(t *testing.T) {
	work, outside := mcpFixture(t)

	typed := []string{"claude", "--model", "acme/secure-large"}
	got, tag, err := withMCPLimit(Spec{Dir: outside, Argv: typed}, typed)
	if err != nil || tag != "" || &got[0] != &typed[0] || len(got) != len(typed) {
		t.Fatalf("no boundary: %q %q %v, want the same argv untouched", got, tag, err)
	}
	if _, err := os.Stat(mcpConfigDir()); !os.IsNotExist(err) {
		t.Fatalf("no boundary, yet the MCP file folder exists: %v", err)
	}

	workBoundary(t, work, "kanban-work")
	got, tag, err = withMCPLimit(Spec{Dir: work, Argv: typed}, typed)
	if err != nil || tag != "in:kanban-work" {
		t.Fatalf("inside: %q %q %v", got, tag, err)
	}
	names, file := mcpFile(t, got)
	if !slices.Equal(got, []string{"claude", "--model", "acme/secure-large", "--strict-mcp-config", "--mcp-config", file}) || !slices.Equal(names, []string{"kanban-work"}) {
		t.Fatalf("inside: argv %q, file holds %q; want only kanban-work, given by file", got, names)
	}
	noSecret(t, "the inside argv", got...)
	if data, _ := os.ReadFile(file); !strings.Contains(string(data), mcpSecret+"-1") {
		t.Fatalf("the file does not hold the server's definition as written: %s", data)
	}

	// Partyline's own server joins the same --mcp-config: claude takes several values after it.
	panel := panelEngineArgs(got, "/bin/ptln", "%1", "sock")
	if n := strings.Count(strings.Join(panel, "\n"), "--mcp-config"); n != 1 || panel[slices.Index(panel, "--mcp-config")+1] != file || !strings.Contains(panel[slices.Index(panel, "--mcp-config")+2], `"partyline"`) {
		t.Fatalf("Partyline's own server is not merged into the one flag: %q", panel)
	}

	got, tag, err = withMCPLimit(Spec{Dir: outside, Argv: typed}, typed)
	if err != nil || tag != "out:board-copy,kanban-work" {
		t.Fatalf("outside: %q %q %v", got, tag, err)
	}
	if names, _ := mcpFile(t, got); !slices.Equal(names, []string{"docs", "kanban-personal"}) || !slices.Contains(got, "--strict-mcp-config") {
		t.Fatalf("outside: argv %q, file holds %q; want docs and kanban-personal only", got, names)
	}

	// A resumed conversation: the flags go before `--`, after which every word is an argument.
	resume := []string{"claude", "--resume", "1f0c", "--", "-not-a-flag"}
	got, _, err = withMCPLimit(Spec{Dir: work, Argv: resume}, resume)
	if err != nil || !slices.Equal(got[:4], []string{"claude", "--resume", "1f0c", "--strict-mcp-config"}) || !slices.Equal(got[len(got)-2:], []string{"--", "-not-a-flag"}) {
		t.Fatalf("resume argv: %q %v", got, err)
	}

	// Allowing none: no file, nothing but the strict flag (Partyline's own comes in the pane).
	workBoundary(t, work)
	if got, tag, err = withMCPLimit(Spec{Dir: work, Argv: typed}, typed); err != nil || tag != "in:" || !slices.Equal(got, append(slices.Clone(typed), "--strict-mcp-config")) {
		t.Fatalf("allowing none: %q %q %v", got, tag, err)
	}
	own := []string{"claude", "--mcp-config", "/tmp/mine.json"}
	if _, _, err = withMCPLimit(Spec{Dir: work, Argv: own}, own); err == nil || !strings.Contains(err.Error(), "--mcp-config") {
		t.Fatalf("a typed --mcp-config in a boundary: %v, want refused", err)
	}
	writeFixture(t, claudeManagedMCP(), `{}`)
	if _, _, err = withMCPLimit(Spec{Dir: work, Argv: typed}, typed); err == nil || !strings.Contains(err.Error(), "refuses --strict-mcp-config") {
		t.Fatalf("with a managed MCP configuration: %v, want refused", err)
	}
}

// Codex: every server it may not have switched off, after everything typed; in a boundary its
// plugins and apps too.
func TestBoundaryMCPLimitsCodex(t *testing.T) {
	work, outside := mcpFixture(t)
	typed := []string{"codex", "-m", "acme/secure-large"}
	if got, tag, err := withMCPLimit(Spec{Dir: outside}, typed); err != nil || tag != "" || &got[0] != &typed[0] {
		t.Fatalf("no boundary: %q %q %v", got, tag, err)
	}
	workBoundary(t, work, "kanban-work")
	off := func(name, kind, stand string) []string {
		return []string{"-c", "mcp_servers." + name + "." + kind + "=" + stand, "-c", "mcp_servers." + name + ".enabled=false"}
	}
	got, tag, err := withMCPLimit(Spec{Dir: work}, typed)
	want := slices.Concat(typed, off("kanban-personal", "url", `"http://127.0.0.1:9/ptln-withheld"`), []string{"-c", "features.plugins=false", "-c", "features.apps=false"})
	if err != nil || tag != "in:kanban-work" || !slices.Equal(got, want) {
		t.Fatalf("inside:\n got %q %q %v\nwant %q", got, tag, err, want)
	}
	noSecret(t, "the inside argv", got...)

	got, tag, err = withMCPLimit(Spec{Dir: outside}, typed)
	if want := slices.Concat(typed, off("kanban-work", "command", `"ptln-withheld"`)); err != nil || tag != "out:kanban-work" || !slices.Equal(got, want) {
		t.Fatalf("outside:\n got %q %q %v\nwant %q", got, tag, err, want)
	}

	// A resumed conversation, and a server typed on the command line: switched off after it.
	resume := []string{"codex", "resume", "019a", "-c", "mcp_servers.extra.command=x", "--", "prompt"}
	got, _, err = withMCPLimit(Spec{Dir: work}, resume)
	if err != nil || !slices.Equal(got[:5], resume[:5]) || !slices.Contains(got, "mcp_servers.extra.enabled=false") || !slices.Equal(got[len(got)-2:], []string{"--", "prompt"}) {
		t.Fatalf("resume argv: %q %v", got, err)
	}
	for _, argv := range [][]string{
		{"codex", "--enable", "plugins"},
		{"codex", "-c", "features.apps=true"},
		{"codex", "-c", "mcp_servers={}"},
	} {
		if _, _, err := withMCPLimit(Spec{Dir: work}, argv); err == nil {
			t.Fatalf("%q in a boundary was not refused", argv)
		}
	}
	writeFixture(t, filepath.Join(os.Getenv("HOME"), ".codex", "config.toml"), "[mcp_servers.\"a.b\"]\ncommand = \"x\"\n")
	if _, _, err := withMCPLimit(Spec{Dir: work}, typed); err == nil || !strings.Contains(err.Error(), "dot") {
		t.Fatalf("a server codex's -c cannot name: %v, want refused", err)
	}
}

// opencode cannot be held to a list per session, and Partyline reads no other engine's MCP
// configuration: refused where the limit would take something away.
func TestBoundaryMCPOpencodeAndOtherEngines(t *testing.T) {
	work, outside := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	oc := []string{"opencode"}
	if _, _, err := withMCPLimit(Spec{Dir: work}, oc); err == nil || !strings.Contains(err.Error(), "kanban-personal") || !strings.Contains(err.Error(), "cannot hold an opencode session to a list") {
		t.Fatalf("opencode inside with a server the boundary does not allow: %v, want refused", err)
	}
	if got, tag, err := withMCPLimit(Spec{Dir: outside}, oc); err != nil || tag != "" || !slices.Equal(got, oc) {
		t.Fatalf("opencode outside with no claimed server: %q %q %v, want unchanged", got, tag, err)
	}
	writeFixture(t, filepath.Join(outside, "opencode.json"), `{"mcp": {"board": {"type": "local", "command": ["kanban-mcp", "--board", "work"]}}}`)
	if _, _, err := withMCPLimit(Spec{Dir: outside}, oc); err == nil || !strings.Contains(err.Error(), "board") {
		t.Fatalf("opencode outside with a copy of a claimed server: %v, want refused", err)
	}
	if _, _, err := withMCPLimit(Spec{Dir: work}, []string{"gemini"}); err == nil || !strings.Contains(err.Error(), "reads no MCP configuration of gemini") {
		t.Fatalf("gemini in a boundary: %v, want refused", err)
	}
	if got, tag, err := withMCPLimit(Spec{Dir: outside}, []string{"gemini"}); err != nil || tag != "" || !slices.Equal(got, []string{"gemini"}) {
		t.Fatalf("gemini outside: %q %q %v, want unchanged", got, tag, err)
	}
	if got, _, err := withMCPLimit(Spec{Dir: work}, []string{"zsh", "-l"}); err != nil || !slices.Equal(got, []string{"zsh", "-l"}) {
		t.Fatalf("a shell: %q %v", got, err)
	}
}

// A claimed server defined under another name is the same server: by its program and
// arguments, or by its address without the query.
func TestBoundaryMCPWithholdsARenamedCopy(t *testing.T) {
	work, outside := mcpFixture(t)
	other := realDir(t, os.Getenv("HOME"), "personal")
	declareBoundaries(t,
		boundary{Path: work, Engines: []string{"claude"}, Models: []string{"*"}, MCP: []string{"kanban-work"}},
		boundary{Path: other, Engines: []string{"claude"}, Models: []string{"*"}, MCP: []string{"kanban-personal"}})
	writeFixture(t, filepath.Join(outside, ".mcp.json"), `{"mcpServers": {"pb": {"type": "http", "url": "https://KANBAN.example.com/mcp/?board=x"}, "unrelated": {"command": "kanban-mcp", "args": ["--board", "other"]}}}`)
	writeFixture(t, filepath.Join(outside, ".claude", "settings.local.json"), `{"enableAllProjectMcpServers": true}`)
	l, err := mcpLimitFor(Spec{Dir: outside}, []string{"claude"})
	if err != nil || !slices.Equal(sortedCopy(l.withheld), []string{"board-copy", "kanban-personal", "kanban-work", "pb"}) {
		t.Fatalf("withheld %q (%v); want both boards, the renamed copy of the work board and the copy of the personal board", l.withheld, err)
	}
	got, _, err := withMCPLimit(Spec{Dir: outside}, []string{"claude"})
	if names, _ := mcpFile(t, got); err != nil || !slices.Equal(names, []string{"docs", "unrelated"}) {
		t.Fatalf("outside both: file holds %q (%v), want docs and unrelated", names, err)
	}
	// In the personal boundary the work board is not allowed, and the personal board is.
	got, _, err = withMCPLimit(Spec{Dir: other}, []string{"claude"})
	if names, _ := mcpFile(t, got); err != nil || !slices.Equal(names, []string{"kanban-personal"}) {
		t.Fatalf("in the personal boundary: %q (%v)", names, err)
	}
}

// The file is the person's definitions: 0600, in a folder kept from sessions outside a
// boundary, and removed once no running process names it.
func TestBoundaryMCPConfigFileIsPrivateAndSwept(t *testing.T) {
	work, outside := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	got, _, err := withMCPLimit(Spec{Dir: work}, []string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	_, file := mcpFile(t, got)
	paths, err := sessionProtectedPaths(Spec{Dir: outside, Argv: []string{"claude"}})
	if err != nil || !slices.Contains(paths, resolveDir(mcpConfigDir())) {
		t.Fatalf("the folder is not kept from a session outside: %q %v", paths, err)
	}
	prev := processArgs
	t.Cleanup(func() { processArgs = prev })
	running := "/usr/bin/claude --strict-mcp-config --mcp-config " + file + "\n"
	processArgs = func() (string, error) { return running, nil }
	info, _ := os.Stat(file)
	sweepMCPConfigs(info.ModTime().Add(10 * mcpConfigGrace))
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("a file a running claude names was removed: %v", err)
	}
	running = "zsh\n"
	sweepMCPConfigs(info.ModTime().Add(mcpConfigGrace / 2))
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("a file within its grace was removed: %v", err)
	}
	sweepMCPConfigs(info.ModTime().Add(10 * mcpConfigGrace))
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the file of a session that ended is still there: %v", err)
	}
}

// Through the real tmux launch and the pane's own wrapper (a stand-in claude records its words):
// a new tab and a relaunch start with only the allowed servers, Partyline's own merged into the
// same --mcp-config, and the pane records the limit.
func TestTmuxLaunchCarriesTheMCPLimit(t *testing.T) {
	modelTmux(t, "ptln-test-mcp1")
	t.Setenv("PARTYLINE_PANEL_TEST_HELPER", "1") // the pane's `<test binary> _panel-engine claude` runs it
	work, _ := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	args := claudeStandIn(t, true)
	check := func(route, words string) {
		t.Helper()
		lines := strings.Split(strings.TrimSpace(words), "\n")
		i := slices.Index(lines, "--mcp-config")
		if !slices.Contains(lines, "--strict-mcp-config") || i < 0 || strings.Count(words, "--mcp-config") != 1 {
			t.Fatalf("%s: claude was not started on one --mcp-config with --strict-mcp-config:\n%s", route, words)
		}
		if names, _ := mcpFile(t, lines[i:]); !slices.Equal(names, []string{"kanban-work"}) || i+2 >= len(lines) || !strings.Contains(lines[i+2], `"partyline"`) {
			t.Fatalf("%s: the file holds %q and the next value is %q", route, names, lines[min(i+2, len(lines)-1)])
		}
		noSecret(t, route+"'s argv", words)
	}
	pane, err := tmuxMerge([]Spec{{Label: "claude · work", Key: "new-claude-1", Argv: []string{"claude"}, Dir: work}})
	if err != nil {
		t.Fatal(err)
	}
	check("tmuxMergeIdentity", waitFile(t, args))
	if out, _ := tmuxCmd("show-options", "-p", "-v", "-t", pane, "@ptln_mcp").Output(); strings.TrimSpace(string(out)) != "in:kanban-work" {
		t.Fatalf("the pane records %q", out)
	}
	if err := os.Remove(args); err != nil {
		t.Fatal(err)
	}
	tgt := &tmuxSessionTarget{pane: pane}
	tgt.SetPendingReattach(Spec{Label: "claude · work", Key: "new-claude-1", Argv: []string{"claude", "--continue"}, Dir: work})
	tgt.drain()
	check("reattach", waitFile(t, args))
}
