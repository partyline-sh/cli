package main

import (
	"os"
	"sort"
	"strings"
	"testing"

	ansix "github.com/charmbracelet/x/ansi"
)

// On All sessions, what is typed after `/` also finds a session by what was said in it: its row
// says so with the words around the match, and it is opened like any other row.
func TestLauncherSearchFindsConversations(t *testing.T) {
	f := newSearchFixture(t)
	f.claude("c1", searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "how do we rotate the heron deploy key"),
		searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:09Z", "thanks"))
	f.claude("c2", searchClaudeSaid("user", "/work/proj", "2026-03-01T10:00:00Z", "heron in the title"))
	f.codex("x1", "/work/second", searchCodexSaid("user", "2026-03-02T09:00:02Z", "unrelated"))
	f.run()
	oldDetails := detailCache
	detailCache = map[string]*aiDetail{}
	t.Cleanup(func() { detailCache = oldDetails })
	m := newLauncherPopup(collectSessions)
	a := m.menu
	a.w, a.h = 140, 30
	for _, k := range []string{"/", "h", "e"} {
		m, _ = launcherPress(m, k)
	}
	if len(a.inConv) != 0 || len(a.view) != 1 { // too short to ask the conversations: the title alone
		t.Fatalf("after two letters: %d rows %v", len(a.view), a.inConv)
	}
	for _, k := range []string{"r", "o"} {
		m, _ = launcherPress(m, k)
	}
	ids := []string{}
	for _, s := range a.view {
		ids = append(ids, s.ID)
	}
	sort.Strings(ids)
	if strings.Join(ids, " ") != "c1 c2" || len(a.inConv) != 1 {
		t.Fatalf("rows for a word said in one session and titled in another: %q %v", ids, a.inConv)
	}
	screen := ansix.Strip(m.View().Content)
	if !strings.Contains(screen, "thanks  in conversation: how do we rotate the heron") || strings.Count(screen, "in conversation:") != 1 {
		t.Fatalf("the row found by its conversation:\n%s", screen)
	}
	// The older screen that shares the filter does not ask the index.
	plain := &aiMenu{all: a.all, meta: map[string]sessMeta{}, w: 80, h: 24, query: "heron"}
	if plain.applyFilter(); len(plain.view) != 1 || plain.inConv != nil {
		t.Fatalf("the shared filter without the screen's flag: %d rows", len(plain.view))
	}
	// No index: the title filter is all there is, and nothing fails.
	if err := os.RemoveAll(searchDir()); err != nil {
		t.Fatal(err)
	}
	if a.applyFilter(); len(a.view) != 1 || len(a.inConv) != 0 {
		t.Fatalf("with no index: %d rows", len(a.view))
	}
}
