package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// `ptln state` lists every session open in Partyline, not only those whose history was written in
// the last 45 seconds: engine, tab title, folder, state and since when. A session inside a data
// boundary carries no title.
func TestStateListsEveryOpenSession(t *testing.T) {
	now := time.Now()
	waitingSince := now.Add(-4 * time.Minute)
	items := []tmuxMenuItem{
		{paneID: "%1", engine: "claude", label: "inventory", dir: "/work/inventory", sessKey: "c1", status: "waiting", since: waitingSince},
		{paneID: "%2", engine: "codex", label: "ledger", dir: "/work/ledger", sessKey: "x1", status: "waiting", since: waitingSince, bound: boundaryMark{in: true}},
		{paneID: "%3", engine: "opencode", label: "notes", dir: "/work/notes", sessKey: "o1", status: "active", elapsed: "45s", since: now, observed: true},
		{paneID: "%4", engine: "claude", label: "web", dir: "/work/web", sessKey: "c2"}, // idle: no status
		{paneID: "%5", label: "shell", dir: "/work"}, // a shell pane: not a session
		{label: "new session", key: "n"},             // a command row
	}
	all := []aiSession{
		{ID: "c1", Tool: "claude", Title: "Make the importer skip rows"},
		{ID: "x1", Tool: "codex", Title: "SECRET ledger plan"},
	}
	prev := stateMenuItems
	t.Cleanup(func() { stateMenuItems = prev })
	stateMenuItems = func([]aiSession) []tmuxMenuItem { return items }
	got := stateFromMenu(items, all)
	if len(got) != 4 {
		t.Fatalf("%d sessions, want 4: %+v", len(got), got)
	}
	want := []struct{ pane, tool, tab, folder, status, title string }{
		{"%1", "claude", "inventory", "/work/inventory", "waiting", "Make the importer skip rows"},
		{"%2", "codex", "ledger", "/work/ledger", "waiting", ""},
		{"%3", "opencode", "notes", "/work/notes", "active", ""},
		{"%4", "claude", "web", "/work/web", "idle", ""},
	}
	for i, w := range want {
		g := got[i]
		if g.Pane != w.pane || g.Tool != w.tool || g.Tab != w.tab || g.Folder != w.folder || g.Status != w.status || g.Title != w.title {
			t.Errorf("session %d = %+v, want %+v", i, g, w)
		}
	}
	if got[0].Since != waitingSince.UTC().Format(time.RFC3339) || got[2].Since != "" || got[2].Elapsed != "45s" || !got[1].Bound {
		t.Errorf("since/elapsed/bound: %+v", got)
	}
	ms := currentMachineState()
	b, _ := json.Marshal(ms)
	if ms.Waiting != 2 || len(ms.Sessions) != 4 || strings.Contains(string(b), "SECRET") || ms.Web == nil || ms.Loops == nil {
		t.Fatalf("state = %s", b)
	}
}
