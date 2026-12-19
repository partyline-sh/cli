package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The list through the commands and the file: --mcp, --mcp-add, --mcp-rm, Partyline's own
// always there, and a file written before the list existed read as allowing none.
func TestBoundaryMCPListRoundTrip(t *testing.T) {
	work, _ := mcpFixture(t)
	out, err := runBoundary("", "add", work, "--engines", "claude", "--models", "*", "--mcp", "kanban-work,partyline")
	if err != "" || !strings.Contains(out, "  mcp servers    kanban-work, and Partyline's own (partyline)\n") {
		t.Fatalf("add --mcp: %q %v", out, err)
	}
	for _, c := range []struct{ args, want, wantErr string }{
		{"--mcp-add docs,kanban-work", "kanban-work, docs, and Partyline's own", ""},
		{"--mcp-rm kanban-work", "docs, and Partyline's own", ""},
		{"--mcp-rm partyline", "", "Partyline's own MCP server (partyline) is always allowed and cannot be removed"},
		{"--mcp-rm nothere", "", `"nothere" is not in the boundary's MCP list`},
		{"--mcp a --mcp-add b", "", "--mcp gives the whole list"},
		{"--mcp none", "none besides Partyline's own (partyline)", ""},
		{"--mcp a,b", "a, b, and Partyline's own", ""},
	} {
		out, err := runBoundary("", append([]string{"edit", work}, strings.Fields(c.args)...)...)
		if c.wantErr != "" {
			if !strings.Contains(err, c.wantErr) {
				t.Fatalf("edit %s: %q, want error %q", c.args, err, c.wantErr)
			}
			continue
		}
		if err != "" || !strings.Contains(out, "  mcp servers    "+c.want) {
			t.Fatalf("edit %s: %q %q", c.args, out, err)
		}
	}
	if out, _ := runBoundary("", "edit", work, "--mcp-add", "c"); !strings.Contains(out, mcpCredentialNote) {
		t.Fatalf("edit --mcp-add does not say a claim leaves the credential readable:\n%s", out)
	}
	_, _ = runBoundary("", "edit", work, "--mcp-rm", "c")
	data, _ := os.ReadFile(boundariesPath())
	if !strings.Contains(string(data), `"mcp": [`) {
		t.Fatalf("the list is not in the file:\n%s", data)
	}
	groups, perr := parseBoundaryGroups(data)
	if perr != nil || !slices.Equal(groups[0].MCP, []string{"a", "b"}) {
		t.Fatalf("read back: %v %v", groups, perr)
	}
	if _, err := runBoundary("", "add", work, "--to", "x", "--mcp-add", "a"); err == "" {
		t.Fatal("--mcp-add was taken by add")
	}

	// A file from before: no "mcp", read as none, said once.
	writeFixture(t, boundariesPath(), `{"boundaries": [{"path": "`+work+`", "engines": ["claude"], "models": ["*"]}]}`)
	_ = os.Remove(mcpNotedPath())
	groups, perr = parseBoundaryGroups([]byte(`{"boundaries": [{"path": "` + work + `", "engines": ["claude"], "models": ["*"]}]}`))
	if perr != nil || len(groups[0].MCP) != 0 {
		t.Fatalf("an older file: %v %v", groups, perr)
	}
	first, _ := runBoundary("", "ls")
	again, _ := runBoundary("", "ls")
	if !strings.Contains(first, mcpLegacyHead) || !strings.Contains(first, work) || strings.Contains(again, mcpLegacyHead) {
		t.Fatalf("the note is not said exactly once:\nfirst %q\nagain %q", first, again)
	}
	if strings.Contains(mustRead(t, boundariesPath()), `"mcp"`) {
		t.Fatal("reading wrote the list into the file")
	}
}

// `add` lists the servers sessions in the folder had, by name: no definition, no credential.
func TestBoundaryAddListsMCPNamesOnly(t *testing.T) {
	work, _ := mcpFixture(t)
	writeFixture(t, filepath.Join(work, ".mcp.json"), `{"mcpServers": {"work-tools": {"type": "http", "url": "https://tools.example.com/mcp?key=`+mcpSecret+`-5", "headers": {"X-Api-Key": "`+mcpSecret+`-6"}}}}`)
	out, err := runBoundary("", "add", work, "--engines", "claude", "--models", "*")
	if err != "" {
		t.Fatal(err)
	}
	want := "MCP servers configured for sessions in this folder:\n" +
		"  claude    docs, kanban-personal, kanban-work, work-tools\n" +
		"  codex     kanban-personal, kanban-work\n" +
		"  opencode  kanban-personal\n" +
		"A session here gets only Partyline's own (partyline). Allow one with `ptln boundary edit " + work + " --mcp-add <name>`.\n"
	if !strings.Contains(out, want) {
		t.Fatalf("add:\n%s\nwant it to hold:\n%s", out, want)
	}
	noSecret(t, "add's output", out)
	check, _ := runBoundary("", "check", work)
	noSecret(t, "check's output", check)
	if !strings.Contains(check, "A session in this boundary gets only Partyline's own (partyline).") || !strings.Contains(check, mcpNotCovered) {
		t.Fatalf("check does not say what a session gets:\n%s", check)
	}
	writeFixture(t, filepath.Join(os.Getenv("HOME"), ".codex", "config.toml"), "[mcp_servers.x]\ncommand = \""+mcpSecret+"-7\nargs = [\n")
	_, _, rerr := withMCPLimit(Spec{Dir: work}, []string{"codex"})
	if rerr == nil {
		t.Fatal("a config.toml that cannot be read did not refuse")
	}
	noSecret(t, "the refusal", rerr.Error())
}

// A session started under another limit than it would get now is listed to restart, by `edit`
// and on the Sessions screen; one started under the same limit is not.
func TestBoundaryMCPRestartListing(t *testing.T) {
	work, _ := mcpFixture(t)
	workBoundary(t, work, "kanban-work")
	sessions := []runningSession{
		{pane: "%1", spec: Spec{Label: "old", Argv: []string{"claude"}, Dir: work}},
		{pane: "%2", spec: Spec{Label: "new", Argv: []string{"claude"}, Dir: work}, mcp: "in:kanban-work"},
		{pane: "%3", spec: Spec{Label: "shell", Argv: []string{"zsh"}, Dir: work}},
	}
	runningSessions = func() []runningSession { return sessions }
	t.Cleanup(func() { runningSessions = func() []runningSession { return nil } })
	if state, detail, _ := sessions[0].coverage(); state != "restart needed" || !strings.HasPrefix(detail, mcpCoverDetail) {
		t.Fatalf("a session started before the list: %q %q", state, detail)
	}
	if state, _, _ := sessions[1].coverage(); state != "covered" {
		t.Fatalf("a session started under the list: %q", state)
	}
	out, err := runBoundary("", "edit", work, "--mcp-add", "docs")
	if err != "" || !strings.Contains(out, uncoveredHead) || !strings.Contains(out, "old") || !strings.Contains(out, "new") {
		t.Fatalf("edit does not list both sessions to restart:\n%s", out)
	}
	sessions[1].mcp = "in:docs,kanban-work"
	notes := menuStatuses{}
	prev := menuCoverage
	menuCoverage = func() map[string]runningSession {
		return map[string]runningSession{"%2": sessions[1], "%1": sessions[0]}
	}
	t.Cleanup(func() { menuCoverage = prev })
	menuBoundaryNotes([]tmuxMenuItem{{paneID: "%1", dir: work, engine: "claude"}, {paneID: "%2", dir: work, engine: "claude"}}, notes)
	if s := notes["%1"]; !s.stale || !slices.Contains(s.staleFor, staleMCP) || !strings.Contains(s.note, "restart for its MCP servers") {
		t.Fatalf("the Sessions screen row: %+v", s)
	}
	if s := notes["%2"]; s.stale {
		t.Fatalf("a session under the current list is marked: %+v", s)
	}
}

// Every place that gives a launch the read block also holds it to its MCP limit.
func TestEveryReadBlockSiteLimitsMCP(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "boundary_block.go" || f == "codex_readblock.go" {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			calls := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if id, ok := c.Fun.(*ast.Ident); ok {
						calls[id.Name] = true
					}
				}
				return true
			})
			if (calls["withReadBlock"] || calls["codexBuildBlock"]) && !calls["withMCPLimit"] {
				t.Errorf("%s: %s gives a launch the read block and does not call withMCPLimit", f, fn.Name.Name)
			}
		}
	}
}
