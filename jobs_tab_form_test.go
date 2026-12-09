package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

// Execute one UI command and feed its result back, without starting timer commands.
func jobsTabStep(t *testing.T, m jobsTabModel, c tea.Cmd) jobsTabModel {
	t.Helper()
	if c == nil {
		t.Fatal("missing command")
	}
	model, next := m.Update(c())
	m = model.(jobsTabModel)
	if m.loading && m.modal == "" && next != nil {
		m = jobsTabLoad(t, m, next)
	}
	return m
}
func jobsTabPress(t *testing.T, m jobsTabModel, key string) jobsTabModel {
	t.Helper()
	m, c := jobsTabKey(m, key)
	if c != nil {
		return jobsTabStep(t, m, c)
	}
	return m
}
func jobsTabSetField(t *testing.T, m jobsTabModel, field int, value string) jobsTabModel {
	t.Helper()
	m.form.field = field
	m = jobsTabPress(t, m, "ctrl+u")
	return jobsTabPress(t, m, value)
}
func TestJobsTabForm(t *testing.T) {
	jobsTestSandboxAvailable(t)
	t.Setenv("TZ", "Asia/Tokyo")
	m, _, sibling := jobsTabFixture(t)
	repo := m.rows[0].Repo
	path := jobsYAMLPath(repo)
	before, err := os.ReadFile(path)
	jobsTestOK(t, err)
	m = jobsTabPress(t, m, "n")
	m = jobsTabSetField(t, m, 1, "weekly")
	m = jobsTabSetField(t, m, 2, "prompt.md")
	m = jobsTabSetField(t, m, 3, "weekly fri 09:15")
	m = jobsTabPress(t, m, "enter")
	if m.modal != "review" || m.err != nil {
		t.Fatalf("preview: %s %v", m.modal, m.err)
	}
	if !strings.Contains(m.diff, "+            schedule: 15 9 * * 5") {
		t.Fatalf("missing weekly cron: %s", m.diff)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(before) {
		t.Fatal("preview wrote YAML")
	}
	m = jobsTabPress(t, m, "enter")
	if len(m.rows) != 2 {
		t.Fatalf("saved job missing: %v", m.err)
	}
	if m.rows[0].Def.Hash() != sibling.Hash() || !m.rows[0].Approved {
		t.Fatal("adding job changed sibling definition or approval")
	}
	m.sel = 1
	m = jobsTabPress(t, m, "e")
	m = jobsTabSetField(t, m, 4, "claude")
	m = jobsTabSetField(t, m, 5, "full") // claude runs only with full (no command filesystem sandbox)
	m = jobsTabPress(t, m, "enter")
	m = jobsTabPress(t, m, "enter")
	if m.rows[1].Def.Job.Engine != "claude" {
		t.Fatal("edit not saved")
	}
	saved, _ := os.ReadFile(path)
	m = jobsTabPress(t, m, "D")
	if !strings.Contains(m.diff, "-    weekly:") {
		t.Fatal("delete diff missing job")
	}
	m = jobsTabPress(t, m, "esc")
	got, _ = os.ReadFile(path)
	if string(got) != string(saved) {
		t.Fatal("cancel delete wrote YAML")
	}
	m.sel = 1
	m = jobsTabPress(t, m, "D")
	m = jobsTabPress(t, m, "enter")
	if len(m.rows) != 1 {
		t.Fatal("delete not saved")
	}
	before, _ = os.ReadFile(path)
	m = jobsTabPress(t, m, "n")
	m = jobsTabSetField(t, m, 1, "invalid NAME")
	m = jobsTabSetField(t, m, 2, "missing.md")
	m = jobsTabSetField(t, m, 4, "bad-engine")
	m = jobsTabPress(t, m, "enter")
	if m.modal != "form" || m.err == nil || !strings.Contains(m.err.Error(), "engine") || !strings.Contains(m.err.Error(), "names") {
		t.Fatalf("validation: %s %v", m.modal, m.err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != string(before) {
		t.Fatal("invalid form wrote YAML")
	}
	m = jobsTabPress(t, m, "esc")
	m = jobsTabPress(t, m, "n")
	m = jobsTabPress(t, m, "esc")
	got, _ = os.ReadFile(path)
	if string(got) != string(before) {
		t.Fatal("cancel form wrote YAML")
	}
	// Prompt validation happens before any write, too.
	m = jobsTabPress(t, m, "n")
	m = jobsTabSetField(t, m, 1, "missing")
	m = jobsTabSetField(t, m, 2, "missing.md")
	m = jobsTabPress(t, m, "enter")
	if m.err == nil || !strings.Contains(m.err.Error(), "prompt") {
		t.Fatal("missing prompt accepted")
	}
	got, _ = os.ReadFile(path)
	if string(got) != string(before) {
		t.Fatal("missing prompt wrote YAML")
	}
	// The review is refused when another writer changes the document.
	m = jobsTabPress(t, m, "esc")
	m = jobsTabPress(t, m, "e")
	m = jobsTabSetField(t, m, 4, "claude")
	m = jobsTabSetField(t, m, 5, "full") // claude runs only with full (no command filesystem sandbox)
	m = jobsTabPress(t, m, "enter")
	jobsTestOK(t, m.act.Save(repo, jobsTestJob("concurrent"), jobsTestCoord()))
	m = jobsTabPress(t, m, "enter")
	if m.err == nil || !strings.Contains(m.err.Error(), "changed") {
		t.Fatal("stale diff accepted")
	}
	m = jobsTabPress(t, m, "esc") // review back to form
	m = jobsTabPress(t, m, "esc") // cancel form
	// Existing fields outside the short form survive an edit.
	j := jobsTestJob("limits")
	j.Catchup = "2h"
	j.Limit.Minutes = 42
	j.On.Schedule = "5 */2 * * *"
	jobsTestOK(t, m.act.Save(repo, j, jobsTestCoord()))
	m = jobsTabLoad(t, m, m.load())
	for i, r := range m.rows {
		if r.Def.Job.Name == "limits" {
			m.sel = i
		}
	}
	m = jobsTabPress(t, m, "e")
	m = jobsTabSetField(t, m, 4, "claude")
	m = jobsTabSetField(t, m, 5, "full") // claude runs only with full (no command filesystem sandbox)
	m = jobsTabPress(t, m, "enter")
	m = jobsTabPress(t, m, "enter")
	for _, r := range m.rows {
		if r.Def.Job.Name == "limits" && (r.Def.Job.Catchup != "2h" || r.Def.Job.Limit.Minutes != 42 || r.Def.Job.On.Schedule != "5 */2 * * *") {
			t.Fatal("edit lost unexposed fields")
		}
	}
}
func TestJobsTabActions(t *testing.T) {
	m, r, d := jobsTabFixture(t)
	jobsTestOK(t, m.act.Revoke(d.ID()))
	jobsTestOK(t, r.Approvals.Revoke(d.ID()))
	m = jobsTabLoad(t, m, m.load())
	m = jobsTabPress(t, m, "r")
	if !errors.Is(m.err, jobs.ErrNotApproved) {
		t.Fatalf("not-approved refusal: %v", m.err)
	}
	m = jobsTabPress(t, m, "a")
	m = m.sized(120, 38)
	jobsTabContains(t, m, d.Hash(), "Requested capabilities")
	m = jobsTabPress(t, m, "enter")
	if !m.rows[0].Approved {
		t.Fatal("approve failed")
	}
	// Fake runner approvals are separate from the actions' persisted approvals.
	jobsTestOK(t, r.Approvals.Approve(d))
	m = jobsTabPress(t, m, "r")
	if m.rows[0].Active == nil {
		t.Fatal("run did not start")
	}
	id := m.rows[0].Active.ID
	m = jobsTabPress(t, m, "r")
	if !errors.Is(m.err, jobs.ErrBusy) {
		t.Fatalf("busy refusal: %v", m.err)
	}
	m = jobsTabPress(t, m, "p")
	if !m.rows[0].Paused {
		t.Fatal("pause failed")
	}
	m = jobsTabPress(t, m, "p")
	if m.rows[0].Paused {
		t.Fatal("resume failed")
	}
	m = jobsTabPress(t, m, "s")
	run, err := r.Get(id)
	jobsTestOK(t, err)
	if !run.StopVerified || run.HoldsLock() {
		t.Fatal("verified stop retained lock")
	}
	m = jobsTabPress(t, m, "r")
	id = m.rows[0].Active.ID
	r.Leftover = []jobs.Process{{PID: 42, Command: "worker"}}
	m = jobsTabPress(t, m, "s")
	run, err = r.Get(id)
	jobsTestOK(t, err)
	if !run.HoldsLock() {
		t.Fatal("unverified stop released lock")
	}
	m = jobsTabPress(t, m, "A")
	jobsTabContains(t, m, "Termination was not proven", "releases this job's lock")
	run, _ = r.Get(id)
	if run.Accepted {
		t.Fatal("accepted before confirmation")
	}
	m = jobsTabPress(t, m, "esc")
	run, _ = r.Get(id)
	if run.Accepted {
		t.Fatal("cancel accepted")
	}
	m = jobsTabPress(t, m, "A")
	m = jobsTabPress(t, m, "enter")
	run, _ = r.Get(id)
	if !run.Accepted || run.HoldsLock() {
		t.Fatal("accept failed to release lock")
	}
	// Revoke uses the same action surface.
	m = jobsTabPress(t, m, "a")
	m = jobsTabPress(t, m, "enter")
	if m.rows[0].Approved {
		t.Fatal("revoke failed")
	}
	j := d.Job
	j.Capabilities = []jobs.Capability{jobs.CapFull}
	jobsTestOK(t, m.act.Save(m.rows[0].Repo, j, d.Coordination))
	m = jobsTabLoad(t, m, m.load())
	m = jobsTabPress(t, m, "a")
	m = jobsTabPress(t, m, "enter")
	if m.modal != "full" || m.rows[0].Approved {
		t.Fatal("full did not require second confirmation")
	}
	jobsTabContains(t, m, "bypass sandbox and approvals")
	m = jobsTabPress(t, m, "esc")
	if m.rows[0].Approved {
		t.Fatal("cancel approved full")
	}
	m = jobsTabPress(t, m, "a")
	m = jobsTabPress(t, m, "enter")
	m = jobsTabPress(t, m, "enter")
	if !m.rows[0].Approved {
		t.Fatal("full approval failed")
	}
	// Unsupported is reported using the runner's reason.
	unsupported := m.rows[0]
	unsupported.Def.Job.Engine = "unsupported"
	m.rows[0] = unsupported
	m = jobsTabPress(t, m, "r")
	if !errors.Is(m.err, jobs.ErrUnsupported) {
		t.Fatalf("unsupported refusal: %v", m.err)
	}
}

func TestJobsTabFormGoldens(t *testing.T) {
	m := newJobsTabModel(nil)
	m.loading = false
	m.modal = "form"
	m.form = jobsTabForm{values: [12]string{"/workspace/repo", "daily", "prompt.md", "daily 07:00", "codex", "read-repo", "local-only", "America/Vancouver"}}
	m.target = jobRow{Def: jobs.Definition{Job: jobs.Job{Name: "daily", Capabilities: []jobs.Capability{jobs.CapReadRepo, jobs.CapFull}}}}
	m.targetRun = "run-42"
	m.diff = "--- a/.partyline/jobs.yaml\n+++ b/.partyline/jobs.yaml\n@@ -0,0 +1,10 @@\n+coordination:\n+    mode: local-only\n+    tz: America/Vancouver\n+jobs:\n+    daily:\n+        engine: codex\n+        prompt: prompt.md\n+        on:\n+            schedule: 0 7 * * *"
	for _, modal := range []string{"form", "review", "delete", "approve", "full", "accept", "revoke"} {
		for _, size := range [][2]int{{60, 20}, {120, 38}, {4, 2}} {
			m.modal = modal
			m = m.sized(size[0], size[1])
			got := ansix.Strip(m.View().Content)
			if len(strings.Split(got, "\n")) > m.winH {
				t.Fatal("height overflow")
			}
			for _, l := range strings.Split(got, "\n") {
				if ansix.StringWidth(l) > m.w {
					t.Fatal("width overflow")
				}
			}
			if m.w == 4 {
				continue
			}
			path := fmt.Sprintf("testdata/jobs-%s-%dx%d.golden", modal, m.w, m.winH)
			if *updateLoopsTab {
				jobsTestOK(t, os.WriteFile(path, []byte(got), 0644))
			}
			want, err := os.ReadFile(filepath.Clean(path))
			jobsTestOK(t, err)
			if got != string(want) {
				t.Fatalf("%s changed", path)
			}
		}
	}
	m.modal = "form"
	m = m.sized(120, 38)
	m.form.values[1] = "evil\x1b[2J\u202e"
	m.err = errors.New("bad\x1b[2J")
	got := ansix.Strip(m.View().Content)
	if strings.ContainsAny(got, "\x1b\u202e") || !strings.Contains(got, "\\u001b") {
		t.Fatal("form controls not sanitized")
	}
}

func TestJobsTabFormKeyboardAndPresets(t *testing.T) {
	// The form's default (Codex, write-worktree) runs only where job isolation exists; CI is Linux.
	jobsTestSandboxAvailable(t)
	t.Setenv("TZ", "  Asia/Tokyo  ")
	if jobsMachineTZ() != "Asia/Tokyo" {
		t.Fatal("machine timezone override not trimmed")
	}
	m, _, _ := jobsTabFixture(t)
	m = jobsTabPress(t, m, "n")
	if m.form.values[7] != jobsTestCoord().TZ {
		t.Fatal("repository timezone not prefilled")
	}
	m.form.field = 1
	m = jobsTabPress(t, m, "猫x")
	m = jobsTabPress(t, m, "backspace")
	if m.form.values[1] != "猫" {
		t.Fatal("backspace split unicode")
	}
	m = jobsTabPress(t, m, "ctrl+u")
	m = jobsTabPress(t, m, "typed")
	model, _ := m.Update(tea.PasteMsg{Content: "enter"})
	m = model.(jobsTabModel)
	if m.form.values[1] != "typedenter" || m.pending {
		t.Fatal("paste was interpreted as a key")
	}
	m = jobsTabPress(t, m, "tab")
	if m.form.field != 2 {
		t.Fatal("tab did not advance")
	}
	m = jobsTabPress(t, m, "shift+tab")
	if m.form.field != 1 {
		t.Fatal("shift-tab did not go back")
	}
	m.form.values[1] = "presets"
	m.form.values[2] = "prompt.md"
	before, err := os.ReadFile(jobsYAMLPath(m.form.values[0]))
	jobsTestOK(t, err)
	for _, trigger := range []string{"hourly", "daily 23:59", "weekly sun 00:00", "event:loop.accepted", "event:loop.ready", "event:loop.pr_ready", "event:pr.merged", "event:session.idle", "event:chat.message"} {
		m.form.values[3] = trigger
		result := m.preview()().(jobsTabPreview)
		if result.err != nil || result.diff == "" {
			t.Fatalf("trigger %q: %v", trigger, result.err)
		}
	}
	for _, trigger := range []string{"event:", "event:unknown", "daily 25:00", "weekly never 07:00"} {
		m.form.values[3] = trigger
		if result := m.preview()().(jobsTabPreview); result.err == nil {
			t.Fatalf("invalid trigger %q accepted", trigger)
		}
	}
	after, _ := os.ReadFile(jobsYAMLPath(m.form.values[0]))
	if string(before) != string(after) {
		t.Fatal("preview changed YAML")
	}
	m = jobsTabPress(t, m, "esc")
	m = jobsTabPress(t, m, "e")
	name := m.form.values[1]
	m.form.field = 1
	m = jobsTabPress(t, m, "ctrl+u")
	m = jobsTabPress(t, m, "other")
	if m.form.values[1] != name {
		t.Fatal("edit renamed job")
	}
}

func TestJobsTabActionsStayOffLoop(t *testing.T) {
	m, r, _ := jobsTabFixture(t)
	m, cmd := jobsTabKey(m, "r")
	if !m.pending || cmd == nil {
		t.Fatal("run was not queued")
	}
	history, err := r.List("")
	jobsTestOK(t, err)
	if len(history) != 0 {
		t.Fatal("Update started the run")
	}
	model, _ := m.Update(jobsTabLoaded{generation: m.generation, rows: nil})
	m = model.(jobsTabModel)
	if len(m.rows) != 1 {
		t.Fatal("load overwrote pending action")
	}
	_, duplicate := jobsTabKey(m, "r")
	if duplicate != nil {
		t.Fatal("duplicate action queued")
	}
	m = jobsTabStep(t, m, cmd)
	if m.rows[0].Active == nil {
		t.Fatal("command did not start run")
	}
	m = jobsTabPress(t, m, "e")
	model, _ = m.Update(jobsTabLoaded{generation: m.generation, rows: nil})
	m = model.(jobsTabModel)
	if len(m.rows) != 1 || m.modal != "form" {
		t.Fatal("poll overwrote form")
	}
	// Escape from review returns to editable values, then cancels the form.
	m = jobsTabSetField(t, m, 4, "claude")
	m = jobsTabSetField(t, m, 5, "full") // claude runs only with full (no command filesystem sandbox)
	m = jobsTabPress(t, m, "enter")
	m = jobsTabPress(t, m, "esc")
	if m.modal != "form" || m.form.values[4] != "claude" {
		t.Fatal("review back lost form")
	}
	m = jobsTabPress(t, m, "esc")
	// Enter now opens the active run; Stop targets that run.
	m = jobsTabPress(t, m, "enter")
	m = jobsTabPress(t, m, "s")
	m = jobsTabPress(t, m, "enter")
	run, err := r.Get(m.runID)
	jobsTestOK(t, err)
	if !run.StopVerified {
		t.Fatal("live stop missed selected run")
	}
}

func TestJobsTabFormFirstJob(t *testing.T) {
	// The form's default (Codex, write-worktree) runs only where job isolation exists; CI is Linux.
	jobsTestSandboxAvailable(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("TZ", "Asia/Tokyo")
	repo := jobsTestRepo(t)
	m := newJobsTabModel(newJobsActions(t.TempDir(), jobs.Store{Root: t.TempDir()}, &jobs.FakeRunner{}))
	m = jobsTabLoad(t, m, m.Init())
	if len(m.rows) != 0 {
		t.Fatal("expected empty registry")
	}
	m = jobsTabPress(t, m, "n")
	if m.form.values[7] != "Asia/Tokyo" {
		t.Fatal("machine timezone not prefilled for first job")
	}
	for field, value := range map[int]string{0: repo, 1: "first", 2: "prompt.md", 3: "hourly", 7: "UTC"} {
		m = jobsTabSetField(t, m, field, value)
	}
	m = jobsTabPress(t, m, "enter")
	if m.err != nil {
		t.Fatal(m.err)
	}
	if _, err := os.Stat(jobsYAMLPath(repo)); !os.IsNotExist(err) {
		t.Fatal("preview created jobs.yaml")
	}
	m = jobsTabPress(t, m, "enter")
	if len(m.rows) != 1 || m.rows[0].Def.Job.Name != "first" {
		t.Fatalf("first job not registered: %v", m.err)
	}
}

func TestJobsTabDetailReachesLastLine(t *testing.T) {
	m := newJobsTabModel(nil)
	m.screen = 2
	m.loading = false
	m.log = strings.Repeat("output\n", 100) + "last output line"
	m.move(10000)
	jobsTabContains(t, m, "last output line")
}

func TestJobsTabRepositoryCoordination(t *testing.T) {
	m, _, _ := jobsTabFixture(t)
	path := jobsYAMLPath(m.rows[0].Repo)
	before, err := os.ReadFile(path)
	jobsTestOK(t, err)
	// Read the complete block, including fields outside the short form.
	source := strings.Replace(string(before), "mode: local-only", "mode: coordinated\n    remote: origin\n    ref: main", 1)
	jobsTestOK(t, os.WriteFile(path, []byte(source), 0644))
	m = jobsTabPress(t, m, "n")
	if c := m.form.coordination; c.Remote != "origin" || c.Ref != "main" || c.Mode != jobs.ModeCoordinated || c.TZ != jobsTestCoord().TZ {
		t.Fatalf("lost coordination: %+v", c)
	}
	if _, _, err := m.form.definition(); err == nil {
		t.Fatal("coordinated form accepted")
	}
	m = jobsTabPress(t, m, "esc")
	rows := m.rows
	m.rows = nil
	t.Chdir(filepath.Dir(filepath.Dir(path)))
	m = jobsTabPress(t, m, "n")
	if m.form.coordination.Remote != "origin" || m.form.values[7] != jobsTestCoord().TZ {
		t.Fatal("existing jobs.yaml ignored when registry has no rows")
	}
	m = jobsTabPress(t, m, "esc")
	m.rows = rows
	m.rows[0].Problems = []string{"invalid engine"}
	for _, key := range []string{"e", "D", "r"} {
		m = jobsTabPress(t, m, key)
		if !strings.Contains(m.notice, "invalid engine") || m.modal != "" {
			t.Fatalf("missing refusal for %s: %s", key, m.notice)
		}
	}
}

type jobsTabWaitingRunner struct {
	jobs.Runner
	started chan context.Context
}

func (r jobsTabWaitingRunner) Start(ctx context.Context, _ jobs.Definition, _ jobs.StartOptions) (jobs.Run, error) {
	r.started <- ctx
	<-ctx.Done()
	return jobs.Run{}, ctx.Err()
}
func (r jobsTabWaitingRunner) Stop(ctx context.Context, _ string) (jobs.Run, error) {
	return r.Start(ctx, jobs.Definition{}, jobs.StartOptions{})
}
func TestJobsTabCancelPendingRunner(t *testing.T) {
	for _, key := range []string{"r", "s"} {
		t.Run(key, func(t *testing.T) {
			m, runner, _ := jobsTabFixture(t)
			waiting := jobsTabWaitingRunner{Runner: runner, started: make(chan context.Context, 1)}
			m.act.(*localJobsActions).runner = waiting
			m, cmd := jobsTabKey(m, key)
			done := make(chan tea.Msg, 1)
			go func() { done <- cmd() }()
			var ctx context.Context
			select {
			case ctx = <-waiting.started:
			case <-time.After(time.Second):
				t.Fatal("runner did not start")
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("runner has no deadline")
			}
			m = jobsTabPress(t, m, "esc")
			if m.pending || m.cancelAction != nil {
				t.Fatal("escape retained pending action")
			}
			select {
			case result := <-done:
				if !errors.Is(result.(jobsTabActionDone).err, context.Canceled) {
					t.Fatal("runner was not canceled")
				}
				model, _ := m.Update(result)
				if model.(jobsTabModel).err != nil {
					t.Fatal("stale action replaced current state")
				}
			case <-time.After(time.Second):
				t.Fatal("runner did not return after escape")
			}
		})
	}
}

func TestJobsTabHistoryHints(t *testing.T) {
	m, _, _ := jobsTabFixture(t)
	m = jobsTabPress(t, m, "enter")
	m.w = 120
	view := ansix.Strip(m.View().Content)
	if strings.Contains(view, "n new") || !strings.Contains(view, "e edit") || !strings.Contains(view, "b briefing") {
		t.Fatalf("incorrect history hints: %s", view)
	}
}
