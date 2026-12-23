package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// boardBacklog stores a fixed backlog for two invented repositories: ids and order as given.
func boardBacklog(t *testing.T, items ...backlogItem) {
	t.Helper()
	if err := withBacklog(func(b *backlog) error { b.Items = items; return nil }); err != nil {
		t.Fatal(err)
	}
}

func sampleBacklog() []backlogItem {
	added := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	return []backlogItem{
		{ID: "b10001", Repo: "/work/partyline/.git", Title: "Export the board as CSV", Kind: backlogIdea, Idea: "one row per card", AddedBy: "person", Added: added, Order: 1},
		{ID: "b20001", Repo: "/work/secfix/.git", Title: "Rotate the signing key", Kind: backlogBrief, Briefs: []string{goodBrief}, Checks: []string{"go test ./..."}, AddedBy: "session", Added: added, Order: 1},
		{ID: "b10002", Repo: "/work/partyline/.git", Title: "Usage page", Kind: backlogBatch, Briefs: []string{batchBrief("One", "Do one."), batchBrief("Two", "Do two."), batchBrief("Three", "Do three.")}, Checks: []string{"true"}, AddedBy: "session", Added: added, Order: 2},
	}
}

// backlogBoard is the sample board with the stored backlog's cards, its Backlog keys on the real store.
func backlogBoard(t *testing.T) tabModel {
	t.Helper()
	rows := func(now time.Time) []tabRow {
		loops := sampleTabRows(now)
		for i := range loops {
			loops[i].Project = loops[i].Repo // as tabRows fills it, so r filters them too
		}
		return tabWithBacklog(loops)
	}
	m := newTabModel(tabActions{rows: rows, detail: tabDetailText, now: time.Now, backlog: tabBacklogStore()})
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return nm.(tabModel)
}

func boardGolden(t *testing.T, name string, m tabModel) {
	t.Helper()
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}} {
		nm, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		raw := nm.(tabModel).View().Content
		if strings.Count(raw, "\n")+1 > size[1] {
			t.Fatalf("%s: board too tall at %v", name, size)
		}
		for _, line := range strings.Split(raw, "\n") {
			if ansix.StringWidth(line) > size[0] {
				t.Fatalf("%s: board too wide at %v", name, size)
			}
		}
		got := gateANSI.ReplaceAllString(raw, "")
		got = launcherGoldenClock.ReplaceAllStringFunc(got, func(s string) string { return strings.Repeat("·", len([]rune(s))) })
		golden := fmt.Sprintf("testdata/loops-backlog-%s-%dx%d.golden", name, size[0], size[1])
		if *updateLoopsTab {
			_ = os.WriteFile(golden, []byte(got), 0o644)
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%v (generate with -update-loops-tab)", err)
		}
		if got != string(want) {
			t.Errorf("%s changed:\n%s", golden, got)
		}
	}
}

func TestLoopBoardShowsBacklogColumn(t *testing.T) {
	useTheme(t, "Midnight")
	wide := func(m tabModel) string {
		nm, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 45})
		return gateANSI.ReplaceAllString(nm.(tabModel).View().Content, "")
	}

	// No backlog file: the rows are the loops' own, the column is its header, and drawing the board
	// writes nothing.
	now := time.Now()
	if got, want := fmt.Sprintf("%+v", tabWithBacklog(sampleTabRows(now))), fmt.Sprintf("%+v", sampleTabRows(now)); got != want {
		t.Fatalf("with no backlog the board's rows changed:\n%s\n%s", got, want)
	}
	if tabSectionNames[tabBacklog] != "Backlog" || tabBacklog != tabNeedsYou+1 || tabPlanned != tabBacklog+1 {
		t.Fatal("Backlog is the column between Needs you and Planned")
	}
	empty := backlogBoard(t)
	plain := wide(empty)
	if !strings.Contains(plain, "NEEDS YOU  1 of 1") || !strings.Contains(plain, "BACKLOG  0") || strings.Index(plain, "BACKLOG") > strings.Index(plain, "PLANNED") {
		t.Fatalf("the empty column:\n%s", plain)
	}
	empty.col = tabBacklog
	empty.selectCard()
	boardGolden(t, "empty", empty)
	if _, err := os.Stat(backlogPath()); !os.IsNotExist(err) {
		t.Fatal("showing the board created a backlog file")
	}

	// Items from two repositories, in each repository's order; the other columns keep their cards.
	boardBacklog(t, sampleBacklog()...)
	m := backlogBoard(t)
	plain = wide(m)
	for _, want := range []string{"BACKLOG  3", "Export the board as CSV", "idea", "b10001 · partyline", "Usage page", "batch of 3", "Rotate the signing key", "brief", "b20001 · secfix",
		"Batch of 15 steps", "chat as a popup, with pin", "Approve with Touch ID on a", "the watcher", "the Loops tab", "a1b2c3 · partyline", "f70a83 · touchid"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the board does not show %q:\n%s", want, plain)
		}
	}
	if a, b, c := strings.Index(plain, "Export the board as CSV"), strings.Index(plain, "Usage page"), strings.Index(plain, "Rotate the signing key"); !(a < b && b < c) {
		t.Errorf("backlog cards are not by repository, then in its order: %d %d %d", a, b, c)
	}
	m.col = tabBacklog
	m.selectCard()
	boardGolden(t, "items", m)
	if foot := strings.Join(m.boardFooter(), " "); !strings.Contains(foot, "n new") || !strings.Contains(foot, "e edit") || !strings.Contains(foot, "d delete") || strings.Contains(foot, "a approve") {
		t.Errorf("the Backlog column's keys: %s", foot)
	}

	// r narrows the backlog with the rest of the board.
	filtered := tabKey(m, "r")
	if filtered.repo != "partyline" {
		t.Fatalf("r chose %q", filtered.repo)
	}
	plain = wide(filtered)
	if !strings.Contains(plain, "BACKLOG  1 of 2") || !strings.Contains(plain, "Usage page") || strings.Contains(plain, "Rotate the signing key") || strings.Contains(plain, "secfix") || !strings.Contains(plain, "the watcher") {
		t.Errorf("the repository filter:\n%s", plain)
	}
	boardGolden(t, "filter", filtered)

	// ⏎ opens the item's own text.
	open := tabKey(m, "enter")
	if text := open.act.detail(m.rows[m.sel]); !open.detail || !strings.Contains(text, "one row per card") || !strings.Contains(text, "idea · partyline") {
		t.Errorf("⏎ on an idea: detail=%v\n%s", open.detail, text)
	}
	if text := tabDetailText(tabRow{Backlog: "b10002"}); !strings.Contains(text, "Step 2 of 3") || !strings.Contains(text, "Do two.") || !strings.Contains(text, "$ true") {
		t.Errorf("a batch's text:\n%s", text)
	}
	// Where each card is: waiting, being written, starting, and why one did not start.
	states := append(sampleBacklog(), backlogItem{ID: "b20002", Repo: "/work/secfix/.git", Title: "Audit the hooks", Kind: backlogIdea, AddedBy: "person", Order: 2})
	states[0].Status = backlogWriting
	states[1].Reason = "the session that added it is gone; run `ptln loop backlog start b20001` from a session in secfix"
	states[2].Status = backlogStarting
	boardBacklog(t, states...)
	sm := backlogBoard(t)
	sm.col = tabBacklog
	sm.selectCard()
	plain = wide(sm)
	for _, want := range []string{"being written · idea", "starting · batch of 3", "not started · the session", "idea · waiting"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the cards do not say %q:\n%s", want, plain)
		}
	}
	boardGolden(t, "states", sm)
	if text := tabDetailText(tabRow{Backlog: "b20001"}); !strings.Contains(text, "not started: the session that added it is gone; run `ptln loop backlog start b20001`") {
		t.Errorf("an open card does not give the whole reason:\n%s", text)
	}
	// Repositories that start their next item by themselves are named under the column's name, and
	// the top card of each says what holds it, or what it could not find out.
	auto := sampleBacklog()
	auto[0].Held, auto[1].Note = "needs a brief", "allowance not known for Codex"
	if err := withBacklog(func(b *backlog) error {
		b.Items, b.Auto = auto, map[string]bool{"/work/partyline/.git": true, "/work/secfix/.git": true}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	am := backlogBoard(t)
	am.col = tabBacklog
	am.selectCard()
	plain = wide(am)
	for _, want := range []string{"auto: partyline, secfix", "held · needs a brief", "brief · waiting · allowance"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the board does not say %q:\n%s", want, plain)
		}
	}
	boardGolden(t, "auto", am)
	if one := wide(tabKey(am, "r")); !strings.Contains(one, "auto: partyline") || strings.Contains(one, "auto: partyline, secfix") {
		t.Errorf("with a repository chosen, only its switch is named:\n%s", one)
	}
	if err := withBacklog(func(b *backlog) error { b.Items, b.Auto = sampleBacklog(), nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(wide(backlogBoard(t)), "auto:") {
		t.Error("with the switch off everywhere the column still names a repository")
	}

	// The person's text is drawn terminal-safe, on the card and when opened.
	boardBacklog(t, backlogItem{ID: "b30001", Repo: "/work/partyline/.git", Title: "Clear\x1b[2Jthe screen", Kind: backlogIdea, Idea: "and\x1b[31m colour it", Order: 1})
	esc := backlogBoard(t)
	if raw := gateANSI.ReplaceAllString(esc.View().Content, ""); strings.Contains(raw, "\x1b") || strings.Contains(tabDetailText(tabRow{Backlog: "b30001"}), "\x1b") {
		t.Error("an escape in an item's text reached the terminal")
	}
}

// n, e and d on the Backlog column change the stored backlog; other columns' keys do not act on it.
func TestLoopBoardBacklogKeys(t *testing.T) {
	useTheme(t, "Midnight")
	boardBacklog(t, sampleBacklog()...)
	m := tabKey(backlogBoard(t), "r") // partyline: n adds to the repository the board shows
	typed := func(m tabModel, s string) tabModel {
		for _, r := range s {
			m = tabKey(m, string(r))
		}
		return m
	}
	if m = tabKey(m, "n"); m.entry != nil {
		t.Fatal("n opened an entry outside the Backlog column")
	}
	m.col = tabBacklog
	m.selectCard()
	m = typed(tabKey(m, "n"), "Sync with the phone")
	if m.entry == nil || !strings.Contains(strings.Join(m.boardFooter(), " "), "title: Sync with the phone") {
		t.Fatalf("n did not take the title: %+v", m.entry)
	}
	m = tabKey(typed(tabKey(m, "enter"), "list only"), "enter")
	b, _ := loadBacklog()
	items := b.sorted("/work/partyline/.git")
	if m.entry != nil || len(items) != 3 || items[2].Title != "Sync with the phone" || items[2].Idea != "list only" || items[2].Kind != backlogIdea || items[2].Order != 3 || items[2].AddedBy != "person" {
		t.Fatalf("n: %q %+v", m.deleteNote, items)
	}
	if len(m.columnRows(tabBacklog)) != 3 {
		t.Fatal("the new card is not on the board")
	}

	// e: the title, then an idea's text; esc leaves the item alone.
	m.positions[tabBacklog] = 0
	m.selectCard()
	m = tabKey(typed(tabKey(m, "e"), "!"), "esc")
	if b, _ := loadBacklog(); b.find("b10001").Title != "Export the board as CSV" {
		t.Fatal("esc saved the edit")
	}
	m = tabKey(typed(tabKey(typed(tabKey(m, "e"), "!"), "enter"), ", newest first"), "enter")
	b, _ = loadBacklog()
	if it := b.find("b10001"); it.Title != "Export the board as CSV!" || it.Idea != "one row per card, newest first" || it.Order != 1 {
		t.Fatalf("e on an idea: %+v", it)
	}
	// e on a batch changes its title only.
	m.positions[tabBacklog] = 1
	m.selectCard()
	m = tabKey(typed(tabKey(m, "e"), " v2"), "enter")
	b, _ = loadBacklog()
	if it := b.find("b10002"); m.entry != nil || it.Title != "Usage page v2" || len(it.Briefs) != 3 {
		t.Fatalf("e on a batch: %+v", it)
	}

	// d asks, then deletes: the board's own confirmation.
	m = tabKey(m, "d")
	if b, _ := loadBacklog(); b.find("b10002") == nil || !strings.Contains(m.deleteNote, "d again deletes backlog item b10002") {
		t.Fatalf("the first d: %q", m.deleteNote)
	}
	m = tabKey(tabKey(m, "j"), "k") // any other key keeps it
	m = tabKey(tabKey(m, "d"), "d")
	if b, _ := loadBacklog(); b.find("b10002") != nil || len(b.Items) != 3 {
		t.Fatalf("d twice did not delete the card: %+v", b.Items)
	}
	// a and c do nothing to a backlog card.
	for _, key := range []string{"a", "c"} {
		if next := tabKey(m, key); next.after != nil {
			t.Fatalf("%s acted on a backlog card", key)
		}
	}

	// s starts the card's item the way `ptln loop backlog start` does, with the loop start path
	// stood in for: an idea is marked as being written, a brief with a live session starts and
	// leaves, and one with no session stays with the reason on its card.
	var fail error
	loops, _ := standInStarts(t, &fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	// A real checkout on its own branch: a start checks the one recorded on the item.
	repo, checkout, branch, err := backlogPlace(workRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	items = sampleBacklog()
	for i := range items {
		items[i].Repo, items[i].Checkout, items[i].Branch = repo, checkout, branch
	}
	items[1].Order = 3 // the brief, after the idea and the batch
	owned := items[1]
	owned.ID, owned.Title, owned.Order, owned.Session = "b10004", "Owned by a session", 4, &loopSession{Keys: []string{"session-one"}, Engine: "codex", Checkout: checkout}
	boardBacklog(t, append(items, owned)...)
	m = tabKey(backlogBoard(t), "r")
	if m.repo != commonDirName(repo) {
		t.Fatalf("r chose %q, want the scratch repository %q", m.repo, commonDirName(repo))
	}
	m.col = tabBacklog
	m.selectCard()
	// Nobody was asked to write the idea's brief, so its card does not say it is being written.
	if m = tabKey(m, "s"); m.after != nil || !strings.Contains(m.deleteNote, "ptln loop backlog start b10001") || strings.Contains(m.View().Content, "being written") {
		t.Fatalf("s on an idea: %q", m.deleteNote)
	}
	m.positions[tabBacklog] = 2
	m.selectCard()
	m = tabKey(m, "s")
	if b, _ := loadBacklog(); len(*loops) != 0 || !strings.Contains(m.deleteNote, "not started: no session is bound to it; run `ptln loop backlog start b20001` from a session in "+checkout) || !strings.Contains(b.find("b20001").Reason, "session") {
		t.Fatalf("s on a brief nobody's session owns: %q", m.deleteNote)
	}
	if plain := gateANSI.ReplaceAllString(m.View().Content, ""); !strings.Contains(plain, "not started") {
		t.Errorf("the card does not carry the reason:\n%s", plain)
	}
	m.positions[tabBacklog] = 3
	m.selectCard()
	m = tabKey(m, "s")
	if b, _ := loadBacklog(); len(*loops) != 1 || (*loops)[0].who.Keys[0] != "session-one" || b.find("b10004") != nil || !strings.Contains(m.deleteNote, "started b10004 as loop run001") {
		t.Fatalf("s on a brief a session owns: %q, %d starts", m.deleteNote, len(*loops))
	}
	if len(m.columnRows(tabBacklog)) != 3 {
		t.Fatal("the started card is still on the board")
	}
}
