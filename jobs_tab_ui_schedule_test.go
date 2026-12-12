package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

func jobsScheduleFixture() jobsTabModel {
	m := jobsOverviewFixture()
	m.tab = 1
	for i := range m.rows {
		m.rows[i].Def.Coordination.TZ = "America/Phoenix"
		m.rows[i].History = nil
		m.rows[i].Active = nil
		m.rows[i].Last = nil
	}
	m.rows[0].History = []jobs.Run{{ID: "done", JobID: m.rows[0].Def.ID(), State: jobs.Succeeded, Started: m.now.Add(-2 * time.Hour), Ended: m.now.Add(-119 * time.Minute), Slot: jobsSlot(m.now.Add(-2 * time.Hour))}, {ID: "missed", JobID: m.rows[0].Def.ID(), State: jobs.Missed, Started: m.now.Add(-time.Hour), Slot: jobsSlot(m.now.Add(-time.Hour))}}
	m.rows[2].History = append(m.rows[2].History, m.rows[0].History[1])
	m.rows[2].History[0].JobID = m.rows[2].Def.ID()
	m.rows[0].History = m.rows[0].History[:1]
	event := m.rows[0]
	event.Def.Job.Name = "events"
	event.Def.Job.On = jobs.Trigger{Event: "session.idle"}
	event.History = nil
	m.rows = append(m.rows, event)
	return m
}
func TestJobsTabUIScheduleGolden(t *testing.T) {
	old := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = old })
	for _, size := range [][2]int{{120, 38}, {80, 24}} {
		m := jobsScheduleFixture()
		m = m.sized(size[0], size[1])
		got := ansix.Strip(m.View().Content)
		path := fmt.Sprintf("testdata/jobs-schedule-%dx%d.golden", m.w, m.winH)
		if *updateLoopsTab {
			jobsTestOK(t, os.WriteFile(path, []byte(got), 0644))
		}
		want, err := os.ReadFile(path)
		jobsTestOK(t, err)
		if got != string(want) {
			t.Fatalf("%s changed:\n%s", path, got)
		}
		for _, line := range strings.Split(got, "\n") {
			if ansix.StringWidth(line) > m.w {
				t.Fatal("width overflow")
			}
		}
		if len(strings.Split(got, "\n")) > m.winH {
			t.Fatal("height overflow")
		}
		m = jobsTabPress(t, m, "pgdown")
		m = jobsTabPress(t, m, "pgdown")
		jobsTabContains(t, m, "Changing the schedule needs re-approval")
	}
}
func TestJobsTabUISchedulePlanned(t *testing.T) {
	old := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = old })
	m := jobsScheduleFixture()
	r := m.rows[0]
	r.Def.Coordination.TZ = "America/Edmonton"
	r.History = nil
	m.scheduleWeek = 1
	cells := m.scheduleCells(r)
	after := m.scheduleStart(r).Add(-time.Nanosecond)
	for d := 0; d < 7; d++ {
		want := nextJobsRun(r.Def.Job.On.Schedule, r.Def.Coordination.TZ, after)
		if len(cells[d]) != 1 || !cells[d][0].at.Equal(want) {
			t.Fatalf("day %d: %v want %v", d, cells[d], want)
		}
		after = want
	}
	// Also cover the spring clock change using exactly the watcher's DST policy.
	m.now = time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)
	m.scheduleWeek = 0
	r.Def.Job.On.Schedule = "30 2 * * *"
	cells = m.scheduleCells(r)
	if len(cells[1]) != 0 {
		t.Fatal("nonexistent DST time was planned")
	}
}
func TestJobsTabUIScheduleTZ(t *testing.T) {
	old := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = old })
	m := jobsScheduleFixture()
	jobsTabContains(t, m, "differs from Mac (UTC)")
	for i := range m.rows {
		m.rows[i].Def.Coordination.TZ = "UTC"
	}
	if strings.Contains(m.View().Content, "differs from Mac") {
		t.Fatal("spurious timezone note")
	}
}
func TestJobsTabUIScheduleNav(t *testing.T) {
	m := jobsScheduleFixture()
	otherPast := m.rows[2].History[0]
	otherPast.JobID = m.rows[0].Def.ID()
	m.rows[0].History = append(m.rows[0].History, otherPast)
	m = jobsTabPress(t, m, "]")
	if m.scheduleWeek != 1 {
		t.Fatal("next week")
	}
	m = jobsTabPress(t, m, "[")
	m = jobsTabPress(t, m, "[")
	if m.scheduleWeek != -1 {
		t.Fatal("previous week")
	}
	m = jobsTabPress(t, m, "right")
	m = jobsTabPress(t, m, "down")
	if m.scheduleDay != 1 || m.sel != 1 {
		t.Fatal("cell move")
	}
	m = jobsTabPress(t, m, "t")
	if m.scheduleWeek != 0 || m.scheduleDay != 0 {
		t.Fatal("today")
	}
	m = jobsTabPress(t, m, "up")
	m = jobsTabPress(t, m, "right")
	_, cmd := jobsTabKey(m, "enter")
	if cmd != nil {
		t.Fatal("planned run opened")
	}
	m = jobsTabPress(t, m, "left")
	m = jobsTabPress(t, m, "tab")
	other, otherCmd := jobsTabKey(m, "enter")
	if otherCmd == nil || other.runID != "missed" {
		t.Fatal("second past run did not open")
	}
	m = jobsTabPress(t, m, "shift+tab")
	opened, cmd := jobsTabKey(m, "enter")
	if cmd == nil || opened.screen != 2 || opened.runID != "done" {
		t.Fatal("past run did not open")
	}
	for _, key := range []string{"n", "a", "r", "s", "A", "x", "N"} {
		got, cmd := jobsTabKey(m, key)
		if cmd != nil || got.modal != "" {
			t.Fatalf("schedule allowed mutation %s", key)
		}
	}
}
func TestJobsTabUIScheduleCells(t *testing.T) {
	m := jobsScheduleFixture()
	m.scheduleWeek = 1
	for i, word := range []string{"07:00", "needs re-approval", "paused / skipped", "when session.idle"} {
		cells := m.scheduleCells(m.rows[i])
		if len(cells[0]) == 0 || !strings.Contains(cells[0][0].text, word) {
			t.Fatalf("row %d: %v", i, cells)
		}
	}
	m.scheduleWeek = 0
	cells := m.scheduleCells(m.rows[0])
	if len(cells[0]) != 1 || !strings.Contains(cells[0][0].text, "✓ 1:00") {
		t.Fatal(cells[0])
	}
	missed := m.scheduleCells(m.rows[2])
	if len(missed[0]) != 1 || !strings.Contains(missed[0][0].text, "missed") {
		t.Fatal(missed[0])
	}
	panels := strings.Join(m.schedulePanels(), "\n")
	for _, word := range []string{"NEXT UP", "won't start: needs re-approval", "won't start: paused", "IF THE MAC IS ASLEEP", "6 hours", "cron 0 7 * * *", "Changing the schedule needs re-approval"} {
		if !strings.Contains(panels, word) {
			t.Fatalf("missing %q: %s", word, panels)
		}
	}
}

func TestJobsTabUIScheduleCatchupAndBounds(t *testing.T) {
	m := jobsScheduleFixture()
	for _, tc := range []struct{ catchup, want string }{{"90m", "1 hour 30 minutes"}, {"0s", "No catch-up"}, {"", "6 hours"}} {
		m.rows[0].Def.Job.Catchup = tc.catchup
		if got := strings.Join(m.schedulePanels(), "\n"); !strings.Contains(got, tc.want) {
			t.Fatal(got)
		}
	}
	m.macTZ = "America/Phoenix"
	if strings.Contains(m.View().Content, "differs from Mac") {
		t.Fatal("machine zone identity ignored")
	}
	for _, size := range [][2]int{{1, 1}, {20, 8}, {80, 24}} {
		m = m.sized(size[0], size[1])
		got := m.View().Content
		if len(strings.Split(got, "\n")) > m.winH {
			t.Fatal("height overflow")
		}
		for _, line := range strings.Split(got, "\n") {
			if ansix.StringWidth(line) > m.w {
				t.Fatal("width overflow")
			}
		}
	}
}

func BenchmarkJobsTabUIScheduleDense(b *testing.B) {
	m := jobsScheduleFixture()
	r := m.rows[0]
	r.Def.Job.On.Schedule = "* * * * *"
	r.History = nil
	for i := 0; i < b.N; i++ {
		m.scheduleCells(r)
	}
}

func TestJobsTabUIScheduleActions(t *testing.T) {
	m, _, _ := jobsTabFixture(t)
	m = jobsTabPress(t, m, "2")
	m = jobsTabPress(t, m, "p")
	if !m.rows[0].Paused {
		t.Fatal("pause not applied")
	}
	m = jobsTabPress(t, m, "p")
	if m.rows[0].Paused {
		t.Fatal("resume not applied")
	}
	m = jobsTabPress(t, m, "e")
	if m.modal != "form" || !m.form.editing {
		t.Fatal("existing edit form not opened")
	}
	m = jobsTabPress(t, m, "esc")
	if m.tab != 1 || m.modal != "" {
		t.Fatal("edit did not return to Schedule")
	}
}

func TestJobsTabUIScheduleCatchupRunTime(t *testing.T) {
	m := jobsScheduleFixture()
	r := m.rows[0]
	r.History = r.History[:1]
	r.History[0].Started = r.History[0].Started.Add(time.Minute)
	cells := m.scheduleCells(r)
	if !cells[0][0].at.Equal(r.History[0].Started) {
		t.Fatal("caught-up run must show actual start time")
	}
}

func TestJobsTabUIScheduleRangeMatchesWatcher(t *testing.T) {
	for _, tc := range []struct{ expr, zone, after string }{
		{"*/17 * * * *", "UTC", "2026-01-01T00:00:00Z"},
		{"30 1 * * *", "America/Los_Angeles", "2026-10-30T00:00:00Z"},
		{"30 2 * * *", "America/Los_Angeles", "2026-03-06T00:00:00Z"},
		{"15 8 1 * 1", "America/Edmonton", "2026-11-28T00:00:00Z"},
	} {
		after, err := time.Parse(time.RFC3339, tc.after)
		jobsTestOK(t, err)
		before := after.AddDate(0, 0, 7)
		slots := jobsScheduleRuns(tc.expr, tc.zone, after, before, 0)
		cursor := after
		for _, got := range slots {
			want := nextJobsRun(tc.expr, tc.zone, cursor)
			if !got.Equal(want) {
				t.Fatalf("%s %s: %v want %v", tc.expr, tc.zone, got, want)
			}
			cursor = got
		}
		if next := nextJobsRun(tc.expr, tc.zone, cursor); !next.IsZero() && next.Before(before) {
			t.Fatalf("missing slot %v", next)
		}
	}
}

func TestJobsTabUIScheduleScrollAfterCellMove(t *testing.T) {
	m := jobsScheduleFixture()
	m = m.sized(80, 24)
	m = jobsTabPress(t, m, "down")
	m = jobsTabPress(t, m, "down")
	m = jobsTabPress(t, m, "down")
	lines, body, selected := m.scheduleLayout()
	room := m.h - 4 - len(lines)
	before := m.scheduleOffset(selected, len(body), room)
	m = jobsTabPress(t, m, "pgdown")
	if m.scroll <= before {
		t.Fatal("page down moved before the selected cell")
	}
	m = jobsTabPress(t, m, "pgup")
	if m.scroll != before {
		t.Fatal("page up did not return to selected cell")
	}
}
