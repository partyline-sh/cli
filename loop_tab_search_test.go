package main

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// / narrows the board as it is typed and jumps to a column with a match; letters that are keys
// elsewhere are text there; esc brings every card back instead of closing the board.
func TestLoopsBoardSearch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	m = tabKey(m, "/")
	for _, k := range "dead touchid" { // d, e and a are board keys
		m = tabKey(m, string(k))
	}
	if len(m.rows) != 0 || m.deleting != "" || m.after != nil {
		t.Fatalf("typed search: %d rows, deleting %q, after %v", len(m.rows), m.deleting, m.after)
	}
	m = tabKey(tabKey(m, "enter"), "esc")
	if m.search != "" || len(m.rows) != 5 {
		t.Fatalf("esc left search %q with %d rows", m.search, len(m.rows))
	}
	m = tabKey(m, "/")
	for _, k := range "LOOPS touchid" {
		m = tabKey(m, string(k))
	}
	if r, ok := m.current(); !ok || r.RunID != "f70a83" || m.col != tabDone {
		t.Fatalf("search selected %v in column %d", r.RunID, m.col)
	}
	nm, _ := m.Update(tabTick{})
	if m = nm.(tabModel); len(m.rows) != 1 {
		t.Fatal("a refresh dropped the search")
	}
	if out := gateANSI.ReplaceAllString(m.View().Content, ""); !strings.Contains(out, "search: LOOPS touchid") {
		t.Fatal(out)
	}
	if _, cmd := tabKey(m, "enter").Update(tea.KeyPressMsg{Text: "q", Code: 'q'}); cmd == nil {
		t.Fatal("q does not close the board once the search is kept")
	}
}

// Every card drawn in a full column is where a click on it lands, and shows its loop id.
func TestLoopsBoardCompactCards(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	m.rows = nil
	for i := range 40 {
		m.rows = append(m.rows, tabRow{Section: tabNeedsYou, RunID: "run" + string(rune('A'+i%26)) + string(rune('a'+i/26)), Title: "card"})
	}
	m.w, m.h, m.positions = 140, 45, [tabSections]int{20}
	m.selectCard()
	if m.visibleCards() < 5 {
		t.Fatalf("only %d cards fit in 45 rows", m.visibleCards())
	}
	lines := strings.Split(gateANSI.ReplaceAllString(m.View().Content, ""), "\n")
	for slot := range m.visibleCards() {
		y := m.cardsY() + slot*m.cardStride()
		sec, at, ok := m.cardAt(tabMouseLeftX+2, y)
		if !ok || sec != tabNeedsYou || !strings.Contains(lines[y+tabCardRows-1], m.rows[at].RunID) {
			t.Fatalf("slot %d: click lands on %d (%v), drawn %q", slot, at, ok, lines[y+tabCardRows-1])
		}
	}
}

// o adds the finished loops that left the board, and a second o takes them away again.
func TestLoopsBoardOlder(t *testing.T) {
	m, _ := fakeTab(t)
	m.act.allRows = func(now time.Time) []tabRow {
		return append(sampleTabRows(now), tabRow{Section: tabDone, RunID: "old111", State: loopPRReady, Title: "older"})
	}
	if m = tabKey(m, "o"); len(m.columnRows(tabDone)) != 2 {
		t.Fatal("o did not list the older loop")
	}
	if m = tabKey(m, "o"); len(m.columnRows(tabDone)) != 1 {
		t.Fatal("a second o kept it")
	}
	now := time.Now()
	t.Setenv("HOME", t.TempDir())
	r := &loopRun{ID: newLoopID(), Repo: t.TempDir(), State: loopPRReady, Revision: 1, Created: now}
	_ = os.MkdirAll(loopDir(r.ID), 0o700)
	if err := r.save(loopEvent{At: now, Type: "pr_ready", State: loopPRReady}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		days int
		want bool
	}{{2, true}, {4, false}} {
		if got := rowFor(tabBoardRows(now.Add(time.Duration(c.days)*24*time.Hour)), r.ID).RunID != ""; got != c.want {
			t.Errorf("%d days after finishing: on the board %v", c.days, got)
		}
	}
	if rowFor(tabRows(now.Add(4*24*time.Hour)), r.ID).RunID == "" {
		t.Error("other readers lost their seven days")
	}
	later := now.Add(2 * tabDoneFor)
	if rowFor(tabRows(later), r.ID).RunID != "" || rowFor(tabAllRows(later), r.ID).RunID == "" {
		t.Fatal("an old finished loop must be only in tabAllRows")
	}
}

func TestLoopsHideOlderFromAnotherColumn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	m.w = 144
	m.act.allRows = func(now time.Time) []tabRow {
		rows := sampleTabRows(now)
		for range 30 {
			rows = append(rows, tabRow{Section: tabDone, Title: "Old completion"})
		}
		return rows
	}
	m = tabKey(m, "o")
	m.col = tabDone
	m = tabKey(m, "end")
	m = tabKey(m, "h")
	m = tabKey(m, "o")
	_ = m.View()
	if m.columnTop(tabDone, len(m.columnRows(tabDone))) != 0 {
		t.Fatal("remaining Done card is offscreen")
	}
}

func TestLoopsDeleteBatchShrinksUnfocusedColumn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	m.w = 144
	rows := sampleTabRows(time.Now())
	for range 30 {
		rows = append(rows, tabRow{Section: tabPlanned, Detail: "batch queued", Title: "Queued step"})
	}
	m.act.rows = func(time.Time) []tabRow { return rows }
	m.act.remove = func(string) error {
		rows = nil
		return nil
	}
	m.load()
	m.col = tabPlanned
	m = tabKey(m, "end")
	m = tabKey(tabKey(m, "h"), "h") // past the empty Backlog column, to the card that needs you
	m = tabKey(m, "d")
	m = tabKey(m, "d")
	if len(m.rows) != 0 {
		t.Fatal("delete did not reload the emptied board")
	}
	_ = m.View()
}
