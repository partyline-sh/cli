package main

import "testing"

// The rules fingerprint ignores the order lists were written in, and changes with any rule.
func TestBoundaryRulesHash(t *testing.T) {
	a := boundary{Engines: []string{"claude", "opencode"}, Models: []string{"x/*", "y/*"}, DefaultModel: "x/1"}
	b := boundary{Engines: []string{"opencode", "claude"}, Models: []string{"y/*", "x/*"}, DefaultModel: "x/1"}
	if rulesHash(a) != rulesHash(b) {
		t.Fatal("order changed the fingerprint")
	}
	for _, c := range []boundary{{Engines: a.Engines, Models: a.Models}, {Engines: []string{"claude"}, Models: a.Models, DefaultModel: "x/1"}, {Engines: a.Engines, Models: []string{"x/*"}, DefaultModel: "x/1"}} {
		if rulesHash(c) == rulesHash(a) {
			t.Fatalf("%+v has the same fingerprint", c)
		}
	}
}

// The MCP servers a boundary allows are part of its rules: changing them asks for a restart.
func TestBoundaryRulesHashCoversMCP(t *testing.T) {
	a := boundary{Engines: []string{"claude"}, Models: []string{"x/*"}, MCP: []string{"github", "postgres-local"}}
	b := a
	b.MCP = []string{"postgres-local", "github"}
	if rulesHash(a) != rulesHash(b) {
		t.Fatal("the order of the MCP list changed the fingerprint")
	}
	b.MCP = []string{"postgres-local"}
	if rulesHash(a) == rulesHash(b) {
		t.Fatal("taking an MCP server out did not change the fingerprint")
	}
	g := fixGroups()[0]
	it := fixItems()[0]
	it.rulesTag = g.rulesHash()
	g.MCP = []string{"github"}
	if rulesState(it, g) != rulesApply {
		t.Fatal("a session started before an MCP server was allowed does not need a restart to apply it")
	}
}
