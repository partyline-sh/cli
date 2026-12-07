package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

func jobsOverviewFixture() jobsTabModel {
	now := time.Date(2026, 11, 28, 18, 0, 0, 0, time.UTC)
	m := newJobsTabModel(nil)
	m.now = now
	m.loading = false
	m = m.sized(120, 38)
	up := true
	m.watcher = &up
	for i, name := range []string{"briefing", "checks", "weekly"} {
		j := jobs.Job{Name: name, Description: "Repository updates", Engine: "codex", On: jobs.Trigger{Schedule: "0 7 * * *"}, Limit: jobs.Limit{Minutes: 30}, Capabilities: []jobs.Capability{jobs.CapWriteWorktree, jobs.CapNetwork}, Notify: []string{"slack"}, State: true}
		row := jobRow{Repo: "/workspace/partyline", Def: jobs.Definition{Job: j, Coordination: jobs.Coordination{TZ: "Asia/Tokyo"}}, Approved: true, Next: now.Add(21 * time.Hour)}
		row.Next = nextJobsRun(j.On.Schedule, row.Def.Coordination.TZ, now)
		row.ApprovalHash = row.Def.Hash()
		if i == 0 {
			run := jobs.Run{ID: "run-live", JobID: row.Def.ID(), State: jobs.Running, Started: now.Add(-15 * time.Minute), Slot: "manual", Phases: []jobs.Phase{{Name: "worktree", EndedAt: now.Add(-14 * time.Minute)}, {Name: "engine"}, {Name: "memory", Note: "skipped"}}}
			row.Active = &run
			row.Deadline = run.Started.Add(30 * time.Minute) // launch.json's own deadline
			row.Last = &run
			row.History = []jobs.Run{run}
			for k := 0; k < 5; k++ {
				row.Activity = append(row.Activity, jobs.Activity{At: now.Add(-time.Duration(5-k) * time.Second), Text: fmt.Sprintf("Activity %d", k)})
			}
		}
		if i == 1 {
			row.Approved = false
			run := jobs.Run{ID: "run-failed", JobID: row.Def.ID(), State: jobs.Failed, Started: now.Add(-time.Hour), Slot: "schedule 2026-11-28T16:00:00Z", Reason: jobsCodexLoginChangedNote, Notify: &jobs.Delivery{Status: "uncertain"}}
			row.Last = &run
			row.History = []jobs.Run{run}
		}
		if i == 2 {
			row.Paused = true
			row.Next = time.Time{}
			row.History = []jobs.Run{{ID: "run-missed", JobID: row.Def.ID(), State: jobs.Missed, Slot: "schedule 2026-11-28T15:00:00Z", Started: now.Add(-3 * time.Hour)}}
		}
		m.rows = append(m.rows, row)
	}
	return m
}
func TestJobsTabUIOverviewGolden(t *testing.T) {
	for _, size := range [][2]int{{120, 38}, {80, 24}} {
		m := jobsOverviewFixture()
		m = m.sized(size[0], size[1])
		got := ansix.Strip(m.View().Content)
		path := fmt.Sprintf("testdata/jobs-overview-%dx%d.golden", m.w, m.winH)
		if *updateLoopsTab {
			jobsTestOK(t, os.WriteFile(path, []byte(got), 0644))
		}
		want, err := os.ReadFile(path)
		jobsTestOK(t, err)
		if got != string(want) {
			t.Fatalf("%s changed:\n%s", path, got)
		}
		if len(strings.Split(got, "\n")) > m.winH {
			t.Fatal("height overflow")
		}
		for _, line := range strings.Split(got, "\n") {
			if ansix.StringWidth(line) > m.w {
				t.Fatal("width overflow")
			}
		}
		// What needs you is first, with the key that handles each item; nothing is in a box.
		jobsTabContains(t, m, "NEEDS YOU  4", "N resend", "a approve", "⏎ open", "JOBS", "running 15m")
		if strings.ContainsAny(got, "╭│╰") && m.w == 80 {
			t.Fatalf("a frame in the narrow overview:\n%s", got)
		}
		if m.w == 80 {
			// One column: the selected job, then today's runs, a page down.
			m = jobsTabPress(t, m, "pgdown")
			jobsTabContains(t, m, "time used", "steps", "NEXT RUNS", "LAST OK", "APPROVAL")
			m = jobsTabPress(t, m, "pgdown")
			jobsTabContains(t, m, "TODAY", "caught up 17:00")
		} else {
			jobsTabContains(t, m, "time used", "15:00 of 30m", "✓ worktree  ● engine", "latest", "NEXT RUNS  Sun 07:00 · Mon 07:00 · Tue 07:00", "LAST OK    never run", "APPROVAL   approved here · e4c814dd", "TODAY", "⏎ live view")
		}
	}
}
func TestJobsTabUIOverviewHeader(t *testing.T) {
	m := jobsOverviewFixture()
	header := strings.Join(m.overviewHeader(), "\n")
	for _, s := range []string{"1 running", "next: briefing Sun 07:00 JST (in 4h 0m)", "watcher running"} {
		if !strings.Contains(header, s) {
			t.Errorf("missing %s: %s", s, header)
		}
	}
	// What needs you is counted on the Jobs tab of the shared header, over that line.
	if top := ansix.Strip(strings.Split(m.View().Content, "\n")[0]); !strings.Contains(top, "J Jobs  4") {
		t.Errorf("the Jobs tab does not count the 4 things that need you: %q", top)
	}
	m.rows = nil
	m.watcher = nil
	header = strings.Join(m.overviewHeader(), "\n")
	for _, s := range []string{"running", "next:", "attention", "watcher"} {
		if strings.Contains(header, s) {
			t.Errorf("empty header contains %s", s)
		}
	}
	m, _ = jobsTabKey(m, "2")
	m.loading = false
	jobsTabContains(t, m, "Schedule ·")
	m, _ = jobsTabKey(m, "3")
	jobsTabContains(t, m, "RUNS · page 1")
	m, _ = jobsTabKey(m, "1")
	m.loading = false
	jobsTabContains(t, m, "No jobs registered")
}
func TestJobsTabUIOverviewAttention(t *testing.T) {
	m := jobsOverviewFixture()
	row := m.rows[1]
	for _, status := range []string{"uncertain", "partial", "failed"} {
		row.History[0].Notify.Status = status
		lines := strings.Join(jobsAttention(row), "\n")
		for _, s := range []string{"delivery " + status, "N resend", "a review and approve", "codex login", "enter open"} {
			if !strings.Contains(lines, s) {
				t.Errorf("missing %s: %s", s, lines)
			}
		}
	}
}
func TestJobsTabUIOverviewToday(t *testing.T) {
	m := jobsOverviewFixture()
	got := strings.Join(m.todayLines(), "\n")
	if !strings.Contains(got, "caught up 17:00") || !strings.Contains(got, "weekly · missed") {
		t.Fatal(got)
	}
	r := m.rows[1].History[0]
	r.ID = "missed-same-slot"
	r.State = jobs.Missed
	m.rows[1].History = append(m.rows[1].History, r)
	got = strings.Join(m.todayLines(), "\n")
	if strings.Contains(got, "checks · missed") || strings.Count(got, "caught up") != 1 {
		t.Fatal(got)
	}
}
func TestJobsTabUIOverviewLiveBox(t *testing.T) {
	m := jobsOverviewFixture()
	got := strings.Join(m.overviewDetail(), "\n")
	if !strings.Contains(got, "["+strings.Repeat("━", 10)+strings.Repeat("─", 10)+"] 15:00 / 30m") {
		t.Fatal(got)
	}
	for _, s := range []string{"[engine]", "worktree", "validate", "deliver", "memory", "last activity 1s ago", "Activity 1", "Activity 4"} {
		if !strings.Contains(ansix.Strip(got), s) {
			t.Errorf("missing %s", s)
		}
	}
	if strings.Contains(got, "Activity 0") || strings.Contains(got, "%") || strings.Contains(m.View().Content, "%") {
		t.Fatal(got)
	}
	// Faint styling is emitted on the skipped phase.
	if !strings.Contains(got, "\x1b[2m") {
		t.Fatal("skipped phase is not dimmed")
	}
}
func TestJobsTabUIOverviewSanitise(t *testing.T) {
	m := jobsOverviewFixture()
	m.rows[0].Activity = []jobs.Activity{{Text: "\x1b[31mplain\x1b[0m\x1b]0;title\a", At: m.now}}
	got := ansix.Strip(strings.Join(m.overviewDetail(), "\n"))
	if strings.ContainsAny(got, "\x1b\a") || !strings.Contains(got, "plain") || strings.Contains(got, "[31m") {
		t.Fatal(got)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "activity.jsonl")
	jobsTestWrite(t, path, strings.Repeat("x", 128*1024)+"\n{\"text\":\"tail\"}\n")
	entries := jobsReadActivity(dir)
	if len(entries) != 1 || entries[0].Text != "tail" {
		t.Fatal(entries)
	}
}
func TestJobsTabUIOverviewResend(t *testing.T) {
	runner, run, posts := notifyFixture(t, "")
	run.Notify.Status = "uncertain"
	jobsTestOK(t, runner.store.Save(run))
	a := newJobsActions(t.TempDir(), runner.store, runner)
	m := newJobsTabModel(a)
	m.loading = false
	m.rows = []jobRow{{Def: jobs.Definition{Job: jobs.Job{Name: "news"}}, History: []jobs.Run{run}}}
	m, c := jobsTabKey(m, "N")
	if c != nil || m.modal != "resend" || len(*posts) != 0 {
		t.Fatal("resend posted before confirmation")
	}
	jobsTabContains(t, m, jobsResendWarning)
	m, c = jobsTabKey(m, "esc")
	if len(*posts) != 0 || m.modal != "" {
		t.Fatal("cancel posted")
	}
	m, c = jobsTabKey(m, "N")
	if c != nil {
		t.Fatal("unexpected command")
	}
	m, c = jobsTabKey(m, "enter")
	if c == nil {
		t.Fatal("missing resend command")
	}
	_, again := jobsTabKey(m, "enter")
	if again != nil {
		t.Fatal("duplicate command while pending")
	}
	done := c().(jobsTabActionDone)
	jobsTestOK(t, done.err)
	if len(*posts) != 1 {
		t.Fatalf("posts: %d", len(*posts))
	}
}
func TestJobsTabUIOverviewExistingKeys(t *testing.T) {
	m, runner, d := jobsTabFixture(t)
	runner.Leftover = []jobs.Process{{PID: 42, Command: "worker"}}
	run, err := runner.Start(t.Context(), d, jobs.StartOptions{Slot: "manual"})
	jobsTestOK(t, err)
	run, err = runner.Stop(t.Context(), run.ID)
	jobsTestOK(t, err)
	m = jobsTabLoad(t, m, m.load())
	m, c := jobsTabKey(m, "A")
	if c != nil || m.modal != "accept" {
		t.Fatal("accept did not require confirmation")
	}
	m = jobsTabPress(t, m, "enter")
	accepted, err := runner.Get(run.ID)
	jobsTestOK(t, err)
	if !accepted.Accepted {
		t.Fatal("accept failed")
	}
	m = jobsTabPress(t, m, "D")
	if m.modal != "delete" || !strings.Contains(m.diff, "-    daily:") {
		t.Fatal("missing delete review")
	}
	m = jobsTabPress(t, m, "esc")
	if len(jobsTestRows(t, m.act)) != 1 {
		t.Fatal("cancel deleted")
	}
	m = jobsTabPress(t, m, "D")
	m = jobsTabPress(t, m, "enter")
	if len(m.rows) != 0 {
		t.Fatal("confirm did not delete")
	}
}
