package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The rows with a boundary declared: its row with its sessions, then "no boundary" and the rest.
// A session not scanned yet is placed by its folder; a session the scan puts in the boundary moves
// under it with the selection staying on its row; a filter lists sessions only.
func TestMenuBoundaryRows(t *testing.T) {
	motionEnv(t)
	items := fixItems()
	items[0].bound = boundaryMark{}                                        // not scanned yet: placed by its folder
	items[1].bound = boundaryMark{in: true, path: "/gone", group: "/gone"} // a boundary since removed
	m := newMenuModel(items, "%3", menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }})
	m.bui.groups = fixGroups()
	m = m.regroup()
	order := func(m menuModel) string {
		var out []string
		for _, i := range m.tabItems(0) {
			it := m.items[i]
			switch {
			case it.head != nil:
				out = append(out, "["+it.head.title+" "+it.head.key+"]")
			case it.sep:
				out = append(out, "-"+it.label)
			default:
				out = append(out, it.num)
			}
		}
		return strings.Join(out, " ")
	}
	if got := order(m); got != "[FINANCE /work/billing] 1 -no boundary 2 3 4 5" {
		t.Fatalf("rows: %s", got)
	}
	if m.items[m.sel].paneID != "%3" || m.items[m.sessionSel].paneID != "%3" {
		t.Fatalf("the selection moved to %q", m.items[m.sel].label)
	}
	nm, _ := m.Update(menuStatuses{"%4": {bound: boundaryMark{in: true, path: fixFolder, group: fixFolder, label: "FINANCE"}}})
	m = nm.(menuModel)
	if got := order(m); got != "[FINANCE /work/billing] 1 4 -no boundary 2 3 5" || m.items[m.sel].paneID != "%3" {
		t.Fatalf("after the scan: %s, selection %q", got, m.items[m.sel].label)
	}
	for _, it := range m.items {
		if it.head != nil && it.head.count != 2 {
			t.Fatalf("the boundary's row counts %d sessions", it.head.count)
		}
	}
	// A session whose membership could not be read is not "no boundary".
	nm, _ = m.Update(menuStatuses{"%4": {bound: boundaryMark{in: true, path: fixFolder, group: fixFolder, label: "FINANCE"}}, "%5": {bound: boundaryMark{in: true, label: "boundary not readable"}}})
	if got := order(nm.(menuModel)); got != "[FINANCE /work/billing] 1 4 -boundary unknown 5 -no boundary 2 3" {
		t.Fatalf("unreadable membership: %s", got)
	}
	m.filter = "notes"
	if got := order(m); got != "4 2" { // the boundary's sessions first, as listed
		t.Fatalf("filtered: %s", got)
	}
	// Commands keep their tab and their order.
	nm, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if rows := nm.(menuModel).tabItems(1); nm.(menuModel).items[rows[0]].label != "start and open" {
		t.Fatalf("commands start with %q", nm.(menuModel).items[rows[0]].label)
	}
}

// A row's note: started above a boundary (read-blocked, needing a restart, or an engine with no
// block), or a restart needed; nothing for a row with nothing to say.
func TestBoundaryRowNotes(t *testing.T) {
	set := boundarySet{groups: fixGroups()}
	for _, c := range []struct {
		it    tmuxMenuItem
		stale bool
		want  string
	}{
		{tmuxMenuItem{engine: "claude", dir: "/work"}, false, "started above FINANCE · read-blocked"},
		{tmuxMenuItem{engine: "codex", dir: "/work"}, true, "started above FINANCE · restart to block"},
		{tmuxMenuItem{engine: "opencode", dir: "/work"}, false, "started above FINANCE · not blocked"},
		{tmuxMenuItem{engine: "claude", dir: "/work/notes"}, true, "restart to block"},
		{tmuxMenuItem{engine: "claude", dir: "/work/notes"}, false, ""},
		{tmuxMenuItem{engine: "claude", dir: fixFolder}, false, ""},
	} {
		if got := boundaryRowNote(set, c.it, c.stale); got != c.want {
			t.Errorf("%s in %s (stale %v): %q", c.it.engine, c.it.dir, c.stale, got)
		}
	}
}
