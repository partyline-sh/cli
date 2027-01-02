package main

import (
	"strings"
	"testing"
)

// The MCP servers on a boundary's screen and in its form.

func mcpGroups() []boundaryGroup {
	g := fixGroups()
	g[0].MCP = []string{"github"}
	return g
}

func TestBoundaryDetailShowsMCP(t *testing.T) {
	m, _ := boundMenu(t, 120, 38, "%1", mcpGroups())
	m = boundPress(m, "up", "enter")
	if got := menuSnapshot(m); !strings.Contains(got, "MCP         partyline (always) · github") {
		t.Fatalf("detail:\n%s", got)
	}
}

func TestBoundaryFormMCP(t *testing.T) {
	m, f := boundMenu(t, 120, 38, "%1", mcpGroups())
	f.mcp = []mcpOffer{{"postgres-local", "~/.claude.json · stdio"}, {"github", "~/.claude.json · http"}}
	m = boundPress(m, "up", "e")
	got := menuSnapshot(m)
	for _, want := range []string{"MCP       servers that may load in its sessions", "[x] partyline", "always on", "[ ] postgres-local", "~/.claude.json · stdio", "[x] github"} {
		if !strings.Contains(got, want) {
			t.Fatalf("form lacks %q:\n%s", want, got)
		}
	}
	at := func(value string) int {
		for i, r := range m.bui.form.rows() {
			if r.kind == "mcp" && r.value == value {
				return i
			}
		}
		t.Fatalf("no row %q", value)
		return 0
	}
	m.bui.form.sel = at("github")
	m = boundPress(m, "space")
	m.bui.form.sel = at("postgres-local")
	m = boundPress(m, "space")
	got = menuSnapshot(m)
	if !strings.Contains(got, "was on") || !strings.Contains(got, "[x] postgres-local") || !strings.Contains(got, "saving shows what restarts to apply it") {
		t.Fatalf("after ticks:\n%s", got)
	}
	m.bui.form.sel = len(m.bui.form.rows()) - 1
	boundPress(m, "enter")
	if f.flags["--mcp"] != "postgres-local" {
		t.Fatalf("saved --mcp %q", f.flags["--mcp"])
	}
	// Unticking everything saves none, not an empty list that means something else.
	m, f = boundMenu(t, 120, 38, "%1", mcpGroups())
	m = boundPress(m, "up", "e")
	m.bui.form.sel = at("github")
	m = boundPress(m, "space")
	m.bui.form.sel = len(m.bui.form.rows()) - 1
	boundPress(m, "enter")
	if f.flags["--mcp"] != "none" {
		t.Fatalf("saved --mcp %q", f.flags["--mcp"])
	}
}
