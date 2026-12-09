package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

func jobsTabKey(m jobsTabModel, key string) (jobsTabModel, tea.Cmd) {
	k := tea.KeyPressMsg{Text: key}
	switch key {
	case "enter":
		k.Code = tea.KeyEnter
		k.Text = ""
	case "esc":
		k.Code = tea.KeyEscape
		k.Text = ""
	case "down":
		k.Code = tea.KeyDown
		k.Text = ""
	}
	model, cmd := m.Update(k)
	return model.(jobsTabModel), cmd
}
func jobsTabLoad(t *testing.T, m jobsTabModel, cmd tea.Cmd) jobsTabModel {
	t.Helper()
	if cmd == nil {
		t.Fatal("missing load command")
	}
	v := cmd()
	if _, ok := v.(jobsTabLoaded); !ok {
		t.Fatalf("expected loaded message: %T", v)
	}
	model, _ := m.Update(v)
	return model.(jobsTabModel)
}
func jobsTabFixture(t *testing.T) (jobsTabModel, *storeRunner, jobs.Definition) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home, repo := t.TempDir(), jobsTestRepo(t)
	store := jobs.Store{Root: t.TempDir()}
	approvals := &jobs.MemApprovals{}
	runner := &storeRunner{FakeRunner: &jobs.FakeRunner{Approvals: approvals}, store: store}
	a := newJobsActions(home, store, runner)
	jobsTestOK(t, a.Save(repo, jobsTestJob("daily"), jobsTestCoord()))
	rows := jobsTestRows(t, a)
	d := rows[0].Def
	jobsTestOK(t, approvals.Approve(d))
	jobsTestOK(t, a.Approve(d))
	m := newJobsTabModel(a)
	return jobsTabLoad(t, m, m.Init()), runner, d
}
func jobsTabOpenRun(t *testing.T, m jobsTabModel) jobsTabModel {
	t.Helper()
	m, c := jobsTabKey(m, "enter")
	m = jobsTabLoad(t, m, c)
	m, c = jobsTabKey(m, "enter")
	return jobsTabLoad(t, m, c)
}
func jobsTabContains(t *testing.T, m jobsTabModel, words ...string) {
	t.Helper()
	v := ansix.Strip(m.View().Content)
	for _, word := range words {
		if !strings.Contains(v, word) {
			t.Fatalf("missing %q in\n%s", word, v)
		}
	}
}
func TestJobsTabList(t *testing.T) {
	m, _, _ := jobsTabFixture(t)
	m = m.sized(120, 38)
	jobsTabContains(t, m, "daily", "NEXT", "approved", "never run")
	jobsTestOK(t, m.act.SetPaused(m.rows[0].Def.ID(), true))
	m = jobsTabLoad(t, m, m.load())
	jobsTabContains(t, m, "paused")
	jobsTestOK(t, m.act.Revoke(m.rows[0].Def.ID()))
	m = jobsTabLoad(t, m, m.load())
	jobsTabContains(t, m, "needs approval")
	// Selection follows identity when another job is inserted ahead of it.
	old := m.rows[0]
	another := old
	another.Def.Job.Name = "another"
	m.rows = append(m.rows, another)
	m.sel = 1
	v := jobsTabLoaded{generation: m.generation, rows: []jobRow{another, old}}
	model, _ := m.Update(v)
	m = model.(jobsTabModel)
	if m.sel != 0 {
		t.Fatal("selection changed identity")
	}
	m.rows = nil
	m.loading = false
	jobsTabContains(t, m, "No jobs registered")
	model, _ = m.Update(jobsTabLoaded{generation: m.generation, err: errors.New("read failed")})
	jobsTabContains(t, model.(jobsTabModel), "Error: read failed")
}
func TestJobsTabHistory(t *testing.T) {
	m, r, d := jobsTabFixture(t)
	run, err := r.Start(context.Background(), d, jobs.StartOptions{Slot: "manual"})
	jobsTestOK(t, err)
	missed := jobs.Run{ID: "missed", JobID: d.ID(), State: jobs.Missed, Started: time.Now().Add(-time.Hour)}
	jobsTestOK(t, r.store.Save(missed))
	m, c := jobsTabKey(m, "enter")
	m = jobsTabLoad(t, m, c)
	jobsTabContains(t, m, "HISTORY", "running", "missed")
	// Reconstruct the actions and model over the same durable store, as on restart.
	a := m.act.(*localJobsActions)
	reopened := newJobsTabModel(newJobsActions(filepath.Dir(filepath.Dir(a.dir)), r.store, r))
	reopened = jobsTabLoad(t, reopened, reopened.Init())
	// Exercise history independently of the new running-job shortcut.
	reopened.rows[0].Active = nil
	reopened, c = jobsTabKey(reopened, "enter")
	reopened = jobsTabLoad(t, reopened, c)
	jobsTabContains(t, reopened, "missed", run.ID)
	m.runSel = 1
	model, _ := m.Update(jobsTabLoaded{generation: m.generation, runs: []jobs.Run{missed, run}})
	m = model.(jobsTabModel)
	if m.runSel != 0 {
		t.Fatal("history selection changed identity")
	}
	m, c = jobsTabKey(m, "esc")
	m = jobsTabLoad(t, m, c)
	if m.screen != 0 {
		t.Fatal("back did not reach list")
	}
	m.rows[0].Active = nil
	m, c = jobsTabKey(m, "enter")
	m = jobsTabLoad(t, m, c)
	model, _ = m.Update(jobsTabLoaded{generation: m.generation, runs: nil})
	jobsTabContains(t, model.(jobsTabModel), "No runs yet")
}
func TestJobsTabRunDetail(t *testing.T) {
	m, r, d := jobsTabFixture(t)
	r.Leftover = []jobs.Process{{PID: 42, Command: "worker --remaining", StartTime: "today"}}
	run, err := r.Start(context.Background(), d, jobs.StartOptions{Slot: "manual"})
	jobsTestOK(t, err)
	run, err = r.Stop(context.Background(), run.ID)
	jobsTestOK(t, err)
	run, err = r.Finish(run.ID, "token", jobs.Result{Token: "token", Status: jobs.Failed, Summary: "work incomplete", Artifacts: []string{"report.txt"}})
	jobsTestOK(t, err)
	m = jobsTabOpenRun(t, m)
	m = m.sized(120, 38)
	jobsTabContains(t, m, "stopped (unverified)", "Started:", "Ended:", "Summary:", "Artifacts:", "Reason:", "PID 42 worker --remaining", "Output log:", "work incomplete", "report.txt")
	m.log = strings.Repeat("line\n", 100)
	m, _ = jobsTabKey(m, "j")
	if m.scroll != 1 {
		t.Fatal("log did not scroll")
	}
	model, _ := m.Update(jobsTabLoaded{generation: m.generation, run: run, log: m.log})
	m = model.(jobsTabModel)
	if m.scroll != 1 {
		t.Fatal("refresh lost scroll")
	}
	m, c := jobsTabKey(m, "esc")
	m = jobsTabLoad(t, m, c)
	if m.screen != 3 {
		t.Fatal("run back did not reach job detail")
	}
	// A response from the former screen must never overwrite current history.
	model, _ = m.Update(jobsTabLoaded{generation: m.generation - 1, err: errors.New("stale")})
	if model.(jobsTabModel).err != nil {
		t.Fatal("stale response applied")
	}
}
func TestJobsTabSmallTerminal(t *testing.T) {
	m, r, d := jobsTabFixture(t)
	_, err := r.Start(context.Background(), d, jobs.StartOptions{Slot: "manual"})
	jobsTestOK(t, err)
	for screen := 0; screen < 3; screen++ {
		if screen == 2 {
			m.log = strings.Repeat("long output 界 with no controls ", 20) + strings.Repeat("\nmore output", 50)
			m.run.Result = &jobs.Result{Summary: strings.Repeat("long summary ", 30), Artifacts: []string{strings.Repeat("path/", 30)}}
		}
		for _, size := range [][2]int{{60, 20}, {120, 38}, {4, 2}} {
			m = m.sized(size[0], size[1])
			a, b := m.View().Content, m.View().Content
			if a != b {
				t.Fatal("nondeterministic view")
			}
			lines := strings.Split(a, "\n")
			if len(lines) > m.winH {
				t.Fatalf("height %d > %d", len(lines), m.winH)
			}
			for _, line := range lines {
				if ansix.StringWidth(line) > m.w {
					t.Fatalf("width exceeds %d: %q", m.w, line)
				}
			}
		}
		if screen < 2 {
			var c tea.Cmd
			m, c = jobsTabKey(m, "enter")
			m = jobsTabLoad(t, m, c)
		}
	}
}
func TestJobsTabSanitises(t *testing.T) {
	m, r, d := jobsTabFixture(t)
	result := jobs.Result{Status: jobs.Succeeded, Summary: "summary\x1b[2J\u202eevil", Artifacts: []string{"artifact\x1b]0;title\a"}}
	// Drive a loaded record to cover every untrusted field independently of execution.
	m.screen = 2
	m.loading = false
	m = m.sized(120, 38)
	m.run = jobs.Run{ID: "id\x1b[2J", State: jobs.Failed, Reason: "reason\x1b[2J", LogPath: "path\x1b[2J", Result: &result, Leftover: []jobs.Process{{Command: "cmd\x1b[2J"}}}
	m.log = "output\x1b[2J\nsecond\x1b]0;evil\a"
	v := ansix.Strip(m.View().Content)
	for _, word := range []string{"Summary: summary\\u202eevil", "output\\u001b", "cmd\\u001b", "artifact\\u001b", "reason\\u001b", "path\\u001b", "\\u202e"} {
		if !strings.Contains(v, word) {
			t.Fatalf("missing sanitized %q in %s", word, v)
		}
	}
	if strings.ContainsAny(v, "\x1b\a\u202e") {
		t.Fatal("terminal controls survived")
	}
	// Exercise the asynchronous log file read as well.
	m, r, d = jobsTabFixture(t)
	run, err := r.Start(context.Background(), d, jobs.StartOptions{})
	jobsTestOK(t, err)
	// The fake does not create log paths; persisted UI data can supply them.
	path := filepath.Join(t.TempDir(), "output.log")
	jobsTestWrite(t, path, "log\x1b[2J\nline2")
	m.screen = 2
	m.runID = run.ID
	loaded := m.load()().(jobsTabLoaded)
	loaded.run.LogPath = path
	// Save and use the durable runner's Get to read this log through the UI command.
	jobsTestOK(t, r.store.Save(loaded.run))
	a := m.act.(*localJobsActions)
	a.runner = newLocalJobsRunner(t.TempDir(), r.store)
	loaded = m.load()().(jobsTabLoaded)
	jobsTestOK(t, loaded.err)
	if loaded.log != "log\x1b[2J\nline2" {
		t.Fatalf("log read: %q", loaded.log)
	}
	jobsTestWrite(t, path, strings.Repeat("x", 8*1024*1024+16))
	loaded = m.load()().(jobsTabLoaded)
	jobsTestOK(t, loaded.err)
	if len(loaded.log) > 8*1024*1024+128 || !strings.Contains(loaded.log, "Showing last 8 MiB") {
		t.Fatal("large log was not bounded and labelled")
	}
	jobsTestOK(t, os.Remove(path))
	loaded = m.load()().(jobsTabLoaded)
	jobsTestOK(t, loaded.err)
	if loaded.log != "No output yet." {
		t.Fatalf("missing log: %q", loaded.log)
	}
}
func TestJobsTabMenuEntry(t *testing.T) {
	items := tmuxCommandItems("ptln")
	count := 0
	for _, it := range items {
		if it.key == "j" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("j has %d bindings", count)
	}
	popup := jobsPopupCommand("ptln", 60, 20)
	if strings.Join(popup[len(popup)-3:], " ") != "ptln jobs tab" || popup[0] != "display-popup" {
		t.Fatalf("wrong popup: %v", popup)
	}
	picked := false
	menu := newMenuModel(items, "", menuActions{pick: func(it tmuxMenuItem) error {
		picked = it.key == "j" && strings.Contains(strings.Join(it.run, " "), "tmux --jobs-tab")
		return nil
	}})
	model, _ := menu.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	final := model.(menuModel)
	if final.after == nil {
		t.Fatal("Jobs did not open")
	}
	jobsTestOK(t, final.after())
	if !picked {
		t.Fatal("wrong menu action")
	}
}
