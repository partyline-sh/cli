package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

func jobsLiveFixture() jobsTabModel {
	m := jobsOverviewFixture()
	r := *m.rows[0].Active
	r.DefinitionHash = m.rows[0].Def.Hash()
	r.Phases = []jobs.Phase{{Name: "worktree", StartedAt: m.now.Add(-15 * time.Minute), EndedAt: m.now.Add(-14 * time.Minute)}, {Name: "engine", StartedAt: m.now.Add(-14 * time.Minute)}, {Name: "memory", Note: "skipped"}}
	m.openRun(r, 0)
	m.worktree = "/workspace/worktrees/run-live"
	m.deadline = r.Started.Add(30 * time.Minute) // launch.json's own deadline
	for i, kind := range []string{"search", "open", "find", "command", "message", "turn"} {
		m.activity = append(m.activity, jobs.Activity{At: m.now.Add(time.Duration(i-6) * time.Second), Kind: kind, Text: "Engine event " + kind})
	}
	m.summary = &jobs.ActivitySummary{Searches: 4, PagesOpened: 3, Commands: 2, Messages: 1, Tokens: &jobs.TokenUsage{Input: 1200, Output: 500}}
	return m
}
func TestJobsTabUILiveGolden(t *testing.T) {
	for _, size := range [][2]int{{120, 38}, {80, 24}} {
		for _, runs := range []bool{false, true} {
			m := jobsLiveFixture()
			m = m.sized(size[0], size[1])
			name := "live"
			if !runs {
				m.run.Notify = &jobs.Delivery{Status: "pending"} // Start records the definition's notify
			}
			if runs {
				name = "runs"
				m.tab = 2
				m.screen = 1
				m.runs = []jobs.Run{m.run, {ID: "old", JobID: m.jobID, Started: m.now.Add(-time.Hour), Ended: m.now.Add(-50 * time.Minute), State: jobs.Succeeded, Result: &jobs.Result{Summary: strings.Repeat("summary ", 20)}, Notify: &jobs.Delivery{Status: "delivered"}}}
			}
			got := ansix.Strip(m.View().Content)
			path := fmt.Sprintf("testdata/jobs-%s-%dx%d.golden", name, m.w, m.winH)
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
		}
	}
}
func TestJobsTabUILivePhases(t *testing.T) {
	m := jobsLiveFixture()
	text := ansix.Strip(strings.Join(m.phaseBoxes(116), "\n"))
	for _, word := range []string{"worktree", "done 1:00", "engine", "current 14:00", "validate", "pending", "deliver", "memory", "skipped"} {
		if !strings.Contains(text, word) {
			t.Errorf("missing %q: %s", word, text)
		}
	}
}
func TestJobsTabUILiveFollow(t *testing.T) {
	m, r, d := jobsTabFixture(t)
	run, err := r.Start(context.Background(), d, jobs.StartOptions{Slot: "manual"})
	jobsTestOK(t, err)
	jobsTestOK(t, r.store.Prepare(&run))
	jobsTestOK(t, r.store.Save(run))
	dir := filepath.Dir(run.LogPath)
	activity := func(n int) {
		t.Helper()
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "{\"at\":\"2026-11-28T18:00:00Z\",\"kind\":\"command\",\"text\":\"event %d\"}\n", i)
		}
		jobsTestOK(t, os.WriteFile(filepath.Join(dir, "activity.jsonl"), []byte(b.String()), 0600))
	}
	activity(30)
	jobsTestOK(t, os.WriteFile(filepath.Join(dir, "launch.json"), []byte(`{"worktree":"/actual/worktree"}`), 0600))
	jobsTestOK(t, os.WriteFile(filepath.Join(dir, "activity-summary.json"), []byte(`{"searches":2,"tokens":{"input_tokens":42,"output_tokens":9}}`), 0600))
	jobsTestOK(t, os.WriteFile(run.LogPath, []byte(strings.Repeat("old line\n", 20000)+"raw newest\x1b[31m\n"), 0600))
	// Load fresh overview so Enter sees the active run.
	m = jobsTabLoad(t, m, m.load())
	m, c := jobsTabKey(m, "enter")
	// Use the persisted record so its real telemetry paths are read by load.
	m.act.(*localJobsActions).runner = newLocalJobsRunner(t.TempDir(), r.store)
	m = jobsTabLoad(t, m, c)
	if !m.live || m.screen != 2 || m.backScreen != 0 {
		t.Fatal("running job did not open live view")
	}
	jobsTabContains(t, m, "event 29")
	if m.summary == nil || m.summary.Tokens == nil || m.summary.Tokens.Input != 42 {
		t.Fatal("usage was not read from disk")
	}
	m, _ = jobsTabKey(m, "f")
	activity(31)
	m = jobsTabLoad(t, m, m.load())
	if m.follow || strings.Contains(ansix.Strip(m.View().Content), "event 30") {
		t.Fatal("follow did not pause")
	}
	m, c = jobsTabKey(m, "f")
	m = jobsTabLoad(t, m, c)
	jobsTabContains(t, m, "event 30")
	m, c = jobsTabKey(m, "l")
	m = jobsTabLoad(t, m, c)
	jobsTabContains(t, m, "RAW LOG", "raw newest")
	f, err := os.OpenFile(run.LogPath, os.O_APPEND|os.O_WRONLY, 0600)
	jobsTestOK(t, err)
	_, err = f.WriteString("raw later\n")
	jobsTestOK(t, err)
	jobsTestOK(t, f.Close())
	model, refresh := m.Update(jobsTabTick{generation: m.generation})
	m = jobsTabLoad(t, model.(jobsTabModel), refresh)
	jobsTabContains(t, m, "raw later")
	if len(m.log) > 64*1024 {
		t.Fatal("raw log read was unbounded")
	}
	if strings.Contains(m.View().Content, "\x1b[31m") {
		t.Fatal("log control escaped sanitizer")
	}
	m, _ = jobsTabKey(m, "w")
	jobsTabContains(t, m, "Worktree: /actual/worktree")
	m, c = jobsTabKey(m, "esc")
	m = jobsTabLoad(t, m, c)
	if m.screen != 0 {
		t.Fatal("back did not restore overview")
	}
}
func TestJobsTabUILiveEnds(t *testing.T) {
	m := jobsLiveFixture()
	final := m.run
	final.State = jobs.Succeeded
	final.Ended = m.now
	model, cmd := m.Update(jobsTabLoaded{generation: m.generation, run: final, now: m.now})
	m = model.(jobsTabModel)
	if !m.live || m.screen != 2 || cmd == nil {
		t.Fatal("ended run closed or stopped refreshing")
	}
	jobsTabContains(t, m, "succeeded", "15:00")
}
func TestJobsTabUILiveRuns(t *testing.T) {
	m, r, d := jobsTabFixture(t)
	now := time.Now()
	for i := 0; i < 29; i++ {
		job := d.ID()
		if i%2 == 1 {
			job = "other#job"
		}
		jobsTestOK(t, r.store.Save(jobs.Run{ID: fmt.Sprintf("run-%02d", i), JobID: job, State: jobs.Succeeded, Started: now.Add(time.Duration(i) * time.Minute)}))
	}
	m, c := jobsTabKey(m, "3")
	m = jobsTabLoad(t, m, c)
	if len(m.runs) != jobsRunsPageSize || m.runs[0].ID != "run-28" || !m.more {
		t.Fatalf("bad first page: %+v", m.runs)
	}
	for i := 1; i < len(m.runs); i++ {
		if !jobs.RunNewer(m.runs[i-1], m.runs[i]) {
			t.Fatal("unordered")
		}
	}
	m, c = jobsTabKey(m, "pgdown")
	m = jobsTabLoad(t, m, c)
	if m.runs[0].ID != "run-16" {
		t.Fatal("bad second page")
	}
	m, c = jobsTabKey(m, "pgup")
	m = jobsTabLoad(t, m, c)
	if m.runs[0].ID != "run-28" {
		t.Fatal("bad previous page")
	}
	m, c = jobsTabKey(m, "enter")
	m = jobsTabLoad(t, m, c)
	if m.live || m.screen != 2 {
		t.Fatal("terminal run did not route to detail")
	}
	m, c = jobsTabKey(m, "esc")
	m = jobsTabLoad(t, m, c)
	if m.tab != 2 || m.screen != 1 {
		t.Fatal("back did not restore Runs")
	}
	run, err := r.Start(context.Background(), d, jobs.StartOptions{Slot: "manual"})
	jobsTestOK(t, err)
	m.runs = []jobs.Run{run}
	m.runSel = 0
	m, c = jobsTabKey(m, "enter")
	m = jobsTabLoad(t, m, c)
	if !m.live {
		t.Fatal("running run did not route live")
	}
	// A run remains stoppable if its job has since been removed.
	m.rows = nil
	m, c = jobsTabKey(m, "s")
	if c != nil || m.modal != "stop" {
		t.Fatal("live stop bypassed confirmation")
	}
	stillRunning, err := r.Get(run.ID)
	jobsTestOK(t, err)
	if stillRunning.State != jobs.Running {
		t.Fatal("stopped before confirmation")
	}
	m = jobsTabPress(t, m, "esc")
	m = jobsTabPress(t, m, "s")
	m = jobsTabPress(t, m, "enter")
	stopped, err := r.Get(run.ID)
	jobsTestOK(t, err)
	if stopped.State != jobs.Stopped {
		t.Fatal("confirmation did not stop selected run")
	}
}

func TestJobsTabUILiveSafetyAndRetention(t *testing.T) {
	m := jobsLiveFixture()
	m.runID = "id\x1b]0;title\a\u202e"
	m.activity = []jobs.Activity{{At: m.now, Kind: "search\x1b[2J", Text: "text\x1b[2J\u202e"}}
	m.worktree = "/path/\x1b[2J\u202e"
	m, _ = jobsTabKey(m, "w")
	text := ansix.Strip(m.View().Content)
	if strings.ContainsAny(text, "\x1b\a\u202e") {
		t.Fatal("untrusted terminal controls survived")
	}
	m = jobsLiveFixture()
	m.summary = nil
	text = strings.Join(m.runFacts(), "\n")
	if strings.Contains(text, "tokens in 0") || !strings.Contains(text, "tokens in       out") {
		t.Fatal("unknown usage shown as zero")
	}
	m.run.DefinitionHash = "different"
	text = strings.Join(m.runFacts(), "\n")
	if !strings.Contains(text, "Run definition unavailable") || strings.Contains(text, "can write") {
		t.Fatal("capabilities guessed from changed definition")
	}
	m = jobsLiveFixture()
	m = m.sized(80, 24)
	// Long delivery text remains reachable without hiding the fixed footer.
	m.rows[0].Def.Job.Notify = []string{strings.Repeat("delivery ", 50)}
	m.run.DefinitionHash = m.rows[0].Def.Hash()
	m, _ = jobsTabKey(m, "pgdown")
	jobsTabContains(t, m, "WHEN IT ENDS", "esc back")
	m = jobsLiveFixture()
	m.follow = false
	m.activityScroll = 2
	anchor := m.activity[2]
	model, _ := m.Update(jobsTabLoaded{generation: m.generation, run: m.run, activity: append([]jobs.Activity(nil), m.activity[1:]...), now: m.now})
	m = model.(jobsTabModel)
	if m.activity[m.activityScroll] != anchor {
		t.Fatal("compaction moved paused activity")
	}
	model, _ = m.Update(jobsTabLoaded{generation: m.generation, run: m.run, activity: []jobs.Activity{{At: m.now, Text: "new retention window"}}, now: m.now})
	m = model.(jobsTabModel)
	if m.activity[m.activityScroll] != anchor {
		t.Fatal("retention loss moved paused activity")
	}
}

func TestJobsTabUILiveRunsMetadataOnly(t *testing.T) {
	store := jobs.Store{Root: t.TempDir()}
	run := jobs.Run{ID: "metadata", JobID: "repo#job", State: jobs.Succeeded, Started: time.Now()}
	jobsTestOK(t, store.Prepare(&run))
	jobsTestOK(t, store.Save(run))
	dir := store.Dir(run.JobID, run.ID)
	jobsTestOK(t, writeJobsJSON(filepath.Join(dir, "launch.json"), jobsLaunch{Token: "token", Worktree: "/unused"}))
	jobsTestOK(t, writeJobsJSON(filepath.Join(run.ResultDir, "result.json"), jobs.Result{Token: "token", Status: jobs.Succeeded, Summary: "late result"}))
	a := newJobsActions(t.TempDir(), store, nil)
	page, _, err := a.RunsPage(nil, 12)
	jobsTestOK(t, err)
	if len(page) != 1 || page[0].Result != nil {
		t.Fatal("Runs list imported a result file")
	}
	saved, err := store.Get(run.JobID, run.ID)
	jobsTestOK(t, err)
	if saved.Result != nil {
		t.Fatal("Runs list wrote a late result")
	}
}
