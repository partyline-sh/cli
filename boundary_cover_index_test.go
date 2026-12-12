package main

import (
	"strings"
	"testing"
)

// A session started before the search index was kept from sessions (an older partyline) needs
// a restart for the index alone. That is said as what it is, never as reading a boundary, and
// it is offered for restart on every boundary's screen.
func TestSessionThatCanReadOnlyTheSearchIndex(t *testing.T) {
	repo, _, outside := blockFixture(t)
	spec := Spec{Label: "claude · notes", Argv: []string{"claude"}, Dir: outside}
	old := runningSession{pane: "%1", spec: spec, cover: encodeCover([]string{repo})}
	state, detail, shown := old.coverage()
	if !shown || state != "restart needed" || detail != coverIndexOnly || strings.Contains(detail, "appeared") {
		t.Fatalf("started before the index was kept from it: %q %q", state, detail)
	}
	now := runningSession{pane: "%2", spec: spec, cover: encodeCover([]string{repo, indexKept(), mcpKept()})}
	if state, _, _ := now.coverage(); state != "covered" {
		t.Fatalf("started with the index kept from it: %q", state)
	}
	never := runningSession{pane: "%3", spec: spec, cover: encodeCover([]string{indexKept(), mcpKept()})}
	if _, detail, _ := never.coverage(); detail != repo+" appeared after it was started" {
		t.Fatalf("a session that can read the boundary is told about the boundary: %q", detail)
	}
	set := loadBoundaries()
	keys := staleGroups(old, set.groups, map[string][]string{})
	if len(keys) != 1 || keys[0] != staleIndex {
		t.Fatalf("which boundaries it can read: %q", keys)
	}
	if both := staleGroups(never, set.groups, map[string][]string{}); len(both) != 1 || both[0] != set.groups[0].key() {
		t.Fatalf("a session that can read the boundary: %q", both)
	}
	here, unknown := staleHere([]tmuxMenuItem{{paneID: "%1", stale: true, staleFor: keys}}, set.groups[0])
	if len(here) != 1 || unknown != 0 {
		t.Fatalf("offered on the boundary's screen: %d, %d unknown", len(here), unknown)
	}
}

// A restricted run started above the index's folder is refused for that reason, not as if the
// index were a boundary's files.
func TestRestrictedRunAboveTheSearchIndexSaysSo(t *testing.T) {
	blockFixture(t)
	err := restrictedRunBlocked(Spec{Label: "the reviewer", Dir: stateDir()}, "Read")
	if err == nil || !strings.Contains(err.Error(), "partyline's conversation search index ("+indexKept()+")") || strings.Contains(err.Error(), "is in a data boundary") {
		t.Fatalf("refusal: %v", err)
	}
}
