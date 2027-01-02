package main

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// The Sessions tab with what sessions started: the row's running count, b's list, the line for
// what closed sessions left, and the x confirmation. Nothing is stopped here.

func menuProcFixture() procState {
	now := time.Now()
	return procState{Sessions: []*procSession{
		{ID: "s1", Name: "ABC POS", Pane: "%1", Opened: now.Add(-time.Hour), Entries: []procEntry{
			{PID: 4101, Start: procStamp(now.Add(-30 * time.Minute)), Command: "node server.js", Ports: []int{3000}, MemMB: 120, Match: procStartedHere},
			{PID: 4102, Start: procStamp(now.Add(-20 * time.Minute)), Command: "npm run dev", Ports: []int{5173}, MemMB: 80, Match: procByFolder},
			{Container: "cafe1234cafe1234", Name: "db", Image: "postgres:16", Ports: []int{5432}, Created: procStamp(now.Add(-10 * time.Minute)), Match: procStartedHere},
		}},
		{ID: "s9", Name: "old docs", Opened: now.Add(-48 * time.Hour), Closed: now.Add(-3 * time.Hour), Entries: []procEntry{
			{PID: 4901, Start: procStamp(now.Add(-40 * time.Hour)), Command: "redis-server", Ports: []int{6379}, MemMB: 8, Match: procStartedHere, Detached: true},
		}},
	}}
}

func menuText(m menuModel) string { return gateANSI.ReplaceAllString(m.View().Content, "") }

func TestMenuRunningRowsAndLeftLine(t *testing.T) {
	m, _ := testMenu(t, "%1")
	nm, _ := m.Update(menuProcs(menuProcFixture()))
	m = nm.(menuModel)
	view := menuText(m)
	for _, want := range []string{"3 running · :3000", "‼ 1 left running from closed sessions · b to review", "b running"} {
		if !strings.Contains(view, want) {
			t.Errorf("Sessions lacks %q:\n%s", want, view)
		}
	}
	if m.items[1].running != "" {
		t.Errorf("a session with nothing shows %q", m.items[1].running)
	}
}

func TestMenuRunningListAndStop(t *testing.T) {
	was := menuNow
	t.Cleanup(func() { menuNow = was })
	menuNow = keysAt(time.Second)
	m, calls := testMenu(t, "%1")
	nm, _ := m.Update(menuProcs(menuProcFixture()))
	m, _ = menuPress(nm.(menuModel), "b")
	if !m.run.open || m.run.left {
		t.Fatalf("b on a session with something running: %+v", m.run)
	}
	psGolden(t, "menu-running.golden", menuRunGolden(m))
	// Stop all leaves the folder match out and says so.
	m, _ = menuPress(m, "down")
	m, _ = menuPress(m, "down")
	m, _ = menuPress(m, "down")
	if r := m.run.rows[m.run.sel]; !r.all || len(r.chosen(m.run.rows)) != 2 {
		t.Fatalf("Stop all row: %+v", r)
	}
	m, _ = menuPress(m, "enter")
	if !strings.Contains(menuText(m), "sure? press y — stop all 2") {
		t.Fatalf("Stop all is not asked for:\n%s", menuText(m))
	}
	m, cmd := menuPress(m, menuConfirmKey)
	if cmd == nil || !m.run.busy || len(calls.picked) != 0 {
		t.Fatalf("y did not start the stop: busy=%v", m.run.busy)
	}
	m = m.runDone(menuRunDone{results: []procStopped{{Entry: menuProcFixture().Sessions[0].Entries[0], How: "SIGTERM"}}, st: menuProcFixture()})
	if !strings.Contains(m.run.note, "✓ stopped 1 · Freed 120 MB and ports :3000") {
		t.Fatalf("report: %q", m.run.note)
	}
	// The last row goes to what closed sessions left; esc goes back to Sessions.
	m, _ = menuPress(m, "down")
	m, _ = menuPress(m, "enter")
	if !m.run.left || len(m.run.rows) != 2 {
		t.Fatalf("left list: %+v", m.run)
	}
	psGolden(t, "menu-left.golden", menuRunGolden(m))
	m, _ = menuPress(m, "esc")
	if m.run.open {
		t.Fatal("esc did not close the list")
	}
}

func TestMenuRunningOnARowWithNothingOpensTheLeftList(t *testing.T) {
	m, _ := testMenu(t, "%2")
	nm, _ := m.Update(menuProcs(menuProcFixture()))
	m, _ = menuPress(nm.(menuModel), "b")
	if !m.run.open || !m.run.left {
		t.Fatalf("b on a row with nothing: %+v", m.run)
	}
}

func TestMenuCloseConfirmationNamesWhatStops(t *testing.T) {
	m, calls := testMenu(t, "%1")
	nm, _ := m.Update(menuProcs(menuProcFixture()))
	m, _ = menuPress(nm.(menuModel), "x")
	if !strings.Contains(menuText(m), "sure? press y — Close and stop 2 running") {
		t.Fatalf("x confirmation:\n%s", menuText(m))
	}
	if len(calls.picked) != 0 {
		t.Fatal("x alone closed something")
	}
}

// menuRunGolden is the list with its ages taken out (they follow the clock).
func menuRunGolden(m menuModel) string {
	var lines []string
	for _, line := range strings.Split(menuText(m), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " "))
		}
	}
	return ageWords.ReplaceAllString(strings.Join(lines, "\n"), "<age>") + "\n"
}

var ageWords = regexp.MustCompile(`\b\d+[smhd]\b`)
