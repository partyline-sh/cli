package main

import (
	"fmt"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestLoopsPageThroughColumnAndFollowRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	rows := []tabRow{}
	for i := 0; i < 96; i++ {
		rows = append(rows, tabRow{RunID: fmt.Sprintf("id-%03d", i), Section: tabDone, Title: fmt.Sprintf("Finished task %d", i)})
	}
	m.act.rows = func(time.Time) []tabRow { return slices.Clone(rows) }
	m.col = tabDone
	m.load()
	m.selectCard()
	press := func(key rune) {
		next, _ := m.Update(tea.KeyPressMsg{Code: key})
		m = next.(tabModel)
	}
	press(tea.KeyPgDown)
	if m.positions[tabDone] != m.visibleCards() {
		t.Fatal("Page Down did not advance a page")
	}
	press(tea.KeyPgUp)
	if m.positions[tabDone] != 0 {
		t.Fatal("Page Up did not return to the top")
	}
	press(tea.KeyEnd)
	if m.positions[tabDone] != 95 {
		t.Fatal("End did not select the last card")
	}
	press(tea.KeyHome)
	if m.positions[tabDone] != 0 {
		t.Fatal("Home did not return to the first card")
	}
	for i := 0; i < 96; i++ {
		press(tea.KeyPgDown)
	}
	r, ok := m.current()
	if !ok || r.RunID != "id-095" {
		t.Fatalf("last card unreachable: %#v", r)
	}
	press(tea.KeyEnter)
	rows[95].Title = "Updated title"
	rows[95].Section = tabInReview
	tick, _ := m.Update(tabTick{})
	m = tick.(tabModel)
	r, ok = m.current()
	if !ok || r.RunID != "id-095" || !m.detail {
		t.Fatalf("open detail lost selected run during a refresh: %#v", r)
	}
}

func TestLoopsWheelSelectsColumnUnderPointer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	m.w = 140
	m.rows = append(m.rows, tabRow{Section: tabDone, RunID: "another", Title: "Another finished run"})
	_, _, width := m.columnLayout()
	x := tabMouseLeftX + int(tabDone)*(width+1)
	next, _ := m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: x, Y: m.cardsY()})
	m = next.(tabModel)
	if m.col != tabDone || m.positions[tabDone] != 1 || m.positions[tabNeedsYou] != 0 {
		t.Fatal("wheel did not move independently in the hovered column")
	}
}

func TestLoopsSelectionSurvivesStartingPlannedStep(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	planned := tabRow{Section: tabPlanned, BatchID: "batch-one", PlanStep: 3, Title: "Prepare"}
	m.rows = []tabRow{planned}
	m.col = tabPlanned
	m.selectCard()
	m.detail = true
	started := planned
	started.Title, started.RunID, started.Section = "Prepare sources", "run-one", tabInProgress
	m.act.rows = func(time.Time) []tabRow { return []tabRow{started} }
	next, _ := m.Update(tabTick{})
	m = next.(tabModel)
	if r, ok := m.current(); !ok || r.RunID != started.RunID || !m.detail {
		t.Fatal("lost the planned step when its run started")
	}
	m.act.rows = func(time.Time) []tabRow { return nil }
	next, _ = m.Update(tabTick{})
	if next.(tabModel).detail {
		t.Fatal("deleted run left stale details open")
	}
}
