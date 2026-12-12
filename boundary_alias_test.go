package main

import "testing"

// A claude session launched on an alias the boundary allows (`--model large`) records the full
// id the alias resolved to. The first id seen for it, when it carries the alias's word, is that
// resolution and is not marked outside; any later, different id is decided by the patterns, and
// the alias never lets another session's model through. The ids are invented.
func TestClaudeAliasResolutionIsNotMarkedOutside(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	inside := resolveDir(t.TempDir())
	declareBoundaries(t, boundary{Path: inside, Engines: []string{"claude"}, Models: []string{"large", "acme/secure-*"}})
	item := func(pane, launch string) tmuxMenuItem {
		return tmuxMenuItem{paneID: pane, sessKey: "new-" + pane, dir: inside, engine: "claude", launchModel: launch}
	}
	outside := func(it tmuxMenuItem, model string) bool { return boundaryMarkFor(it, model).outside }

	a := item("%1", "large")
	if outside(a, "acme-large-20991231") || outside(a, "acme-large-20991231") {
		t.Fatal("the id the allowed alias resolved to is marked outside")
	}
	if !outside(a, "acme-large-30000101") {
		t.Fatal("a second, different id was let through by the alias")
	}
	if !outside(item("%2", "large"), "other-small-1") {
		t.Fatal("an id that does not carry the alias's word was taken as its resolution")
	}
	if !outside(item("%3", "small"), "acme-small-1") {
		t.Fatal("an alias the boundary does not allow let its resolution through")
	}
	if !outside(item("%4", ""), "acme-large-20991231") {
		t.Fatal("a session launched on no alias was let through")
	}
	codex := item("%5", "large")
	codex.engine = "codex"
	if !outside(codex, "acme-large-20991231") {
		t.Fatal("an engine other than claude was given claude's aliases")
	}
	if outside(item("%6", "large"), "acme/secure-large") {
		t.Fatal("an id the patterns allow is marked outside")
	}
}
