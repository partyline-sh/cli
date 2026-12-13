package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

// Exercise the supervisor's environment selection, not ParseActivity with ordinary
// values incorrectly supplied as explicit secrets. Real secrets must stay hidden.
func TestJobsReviewFindingsActivityEnvironment(t *testing.T) {
	t.Setenv("LANG", "C")
	t.Setenv("SHLVL", "1")
	t.Setenv("API_KEY", "abc")
	t.Setenv("PASSWORD", "short")
	f := newJobsRunnerFixture(t, `printf '%s\n' '{"type":"item.completed","item":{"type":"web_search","action":{"type":"search","query":"Claude Code 1.0 features"}}}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"credential abc and short"}}'
printf '{"type":"item.completed","item":{"type":"agent_message","text":"token %s"}}\n' "$PTLN_JOB_TOKEN"
`+jobsRunnerSuccess)
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	run = jobsRunnerWait(t, f.r, run.ID)
	if run.State != jobs.Succeeded {
		t.Fatalf("fake engine failed: %+v", run)
	}
	dir := f.r.store.Dir(run.JobID, run.ID)
	data, err := os.ReadFile(filepath.Join(dir, "activity.jsonl"))
	jobsTestOK(t, err)
	found := false
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var entry jobs.Activity
		jobsTestOK(t, json.Unmarshal(line, &entry))
		if entry.Kind == "search" {
			found = true
			if entry.Text != "Claude Code 1.0 features" {
				t.Errorf("ordinary environment values damage the search text: %q", entry.Text)
			}
		}
	}
	if !found {
		t.Error("the fake engine's search event disappeared")
	}
	var launch jobsLaunch
	jobsTestOK(t, readJobsJSON(filepath.Join(dir, "launch.json"), &launch))
	for _, secret := range []string{"abc", "short", launch.Token} {
		if secret == "" || bytes.Contains(data, []byte(secret)) {
			t.Error("activity must redact secret-named values and the run token")
		}
	}
}

func TestJobsReviewFindingsOverviewSelectedDetail(t *testing.T) {
	m := jobsOverviewFixture()
	base := m.rows[0]
	m.rows = nil
	for i := 0; i < 25; i++ {
		row := base
		row.Def.Job.Name = fmt.Sprintf("job%02d", i)
		row.Def.Job.Description = fmt.Sprintf("Detail for job%02d", i)
		row.Active, row.Last, row.History, row.Activity = nil, nil, nil, nil
		m.rows = append(m.rows, row)
	}
	m.sel = 24
	view := ansix.Strip(m.View().Content)
	if !strings.Contains(view, "Detail for job24") {
		t.Fatalf("scrolling the job list hides the selected detail pane:\n%s", view)
	}
}

func TestJobsReviewFindingsOverviewOnTime(t *testing.T) {
	m := jobsOverviewFixture()
	row := m.rows[0]
	slot := m.now.Add(-time.Hour).Truncate(time.Minute)
	run := jobs.Run{ID: "timely", JobID: row.Def.ID(), State: jobs.Succeeded, Slot: jobsSlot(slot), Started: slot.Add(time.Second), Ended: slot.Add(time.Minute)}
	row.Active, row.Last, row.History = nil, &run, []jobs.Run{run}
	m.rows = []jobRow{row}
	if got := strings.Join(m.todayLines(), "\n"); strings.Contains(got, "caught up") {
		t.Errorf("normal watcher timing is labeled as catch-up: %s", got)
	}
	m.rows[0].History[0].Started = slot.Add(2 * time.Minute)
	m.rows[0].History[0].Ended = slot.Add(3 * time.Minute)
	if got := strings.Join(m.todayLines(), "\n"); !strings.Contains(got, "caught up") {
		t.Errorf("a genuinely late start lost its catch-up label: %s", got)
	}
}

func TestJobsReviewFindingsOverviewLockedTerminal(t *testing.T) {
	for _, state := range []jobs.State{jobs.Stopped, jobs.TimedOut, jobs.Unknown} {
		t.Run(string(state), func(t *testing.T) {
			m := jobsOverviewFixture()
			row := m.rows[0]
			// An older blocked run cannot rely on the TODAY panel for visibility.
			run := jobs.Run{ID: "still-locked", JobID: row.Def.ID(), State: state, Started: m.now.Add(-49 * time.Hour), Ended: m.now.Add(-48 * time.Hour)}
			row.Active, row.Last, row.History = &run, &run, []jobs.Run{run}
			m.rows = []jobRow{row}
			if !run.HoldsLock() {
				t.Fatal("fixture must block future starts")
			}
			if len(jobsAttention(row)) == 0 {
				t.Error("a locked terminal run has no attention entry")
			}
			view := ansix.Strip(m.View().Content)
			if !strings.Contains(view, "▲") || !strings.Contains(strings.ToLower(view), "blocked") {
				t.Errorf("a blocked job looks idle and scheduled normally:\n%s", view)
			}
			run.Accepted = true
			m.rows[0].History = []jobs.Run{run}
			if view := strings.ToLower(ansix.Strip(m.View().Content)); strings.Contains(view, "blocked until accepted") {
				t.Error("accepting the terminal run must clear its blocked status")
			}
		})
	}
}

func TestJobsReviewFindingsLiveDefinitionSnapshot(t *testing.T) {
	m := jobsLiveFixture()
	m.run.Notify = &jobs.Delivery{Status: "pending"}
	// The running job was launched with Slack and a 30-minute budget. Editing
	// its definition must not promise that this run now has neither.
	m.rows[0].Def.Job.Notify = nil
	m.rows[0].Def.Job.Limit.Minutes = 1
	facts := strings.Join(m.runFacts(), "\n")
	if strings.Contains(facts, "no delivery") {
		t.Errorf("the edited definition overrides the run's delivery snapshot:\n%s", facts)
	}
	view := ansix.Strip(m.View().Content)
	if strings.Contains(view, " / 1m") {
		t.Errorf("the edited definition overrides the run's original time budget:\n%s", view)
	}
}

func TestJobsReviewFindingsLiveDeliveryOutcome(t *testing.T) {
	m := jobsLiveFixture()
	m.run.State, m.run.Ended = jobs.Succeeded, m.now
	for i := range m.run.Phases {
		m.run.Phases[i].EndedAt = m.now
	}
	m.run.Notify = &jobs.Delivery{Status: "failed", Reason: "HTTP status 500"}
	view := ansix.Strip(m.View().Content)
	if !strings.Contains(view, "failed") || !strings.Contains(view, "HTTP status 500") {
		t.Errorf("the completed live view hides the delivery outcome:\n%s", view)
	}
	if strings.Contains(view, "s stop") {
		t.Error("the completed live view still advertises Stop")
	}
	updated, cmd := jobsTabKey(m, "s")
	if cmd != nil || updated.modal == "stop" {
		t.Error("an ended run must not offer a stop confirmation")
	}
}

func jobsReviewFindingsWait(t *testing.T, done <-chan struct{}, what string) bool {
	t.Helper()
	select {
	case <-done:
		return true
	case <-time.After(5 * time.Second):
		t.Errorf("timed out waiting for %s", what)
		return false
	}
}

func TestJobsReviewFindingsLiveRefreshDuringDelivery(t *testing.T) {
	r, run, _ := notifyFixture(t, "briefing text")
	run.State, run.Ended = jobs.Running, time.Time{}
	jobsTestOK(t, r.store.Save(run))
	dir := r.store.Dir(run.JobID, run.ID)
	jobsTestOK(t, writeJobsJSON(filepath.Join(dir, "supervisor.json"), jobsSupervisor{PID: os.Getpid()}))
	supReady, supRelease, supDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(supDone)
		_ = withJobsFileLock(jobsSupervisorLock(dir), func() error {
			close(supReady)
			<-supRelease
			return nil
		})
	}()
	defer func() { close(supRelease); jobsReviewFindingsWait(t, supDone, "fake supervisor shutdown") }()
	if !jobsReviewFindingsWait(t, supReady, "fake supervisor lock") {
		return
	}
	entered, posted := make(chan struct{}), make(chan struct{})
	postCtx, cancel := context.WithCancel(context.Background())
	r.notifyPoster = func(ctx context.Context, _, _ string) (int, error) {
		close(entered)
		<-ctx.Done()
		return 0, ctx.Err()
	}
	outcome := run
	outcome.State, outcome.Ended = jobs.Succeeded, time.Now()
	go func() {
		defer close(posted)
		_ = r.deliverNotificationOutcome(postCtx, run.ID, false, &outcome)
	}()
	var loaded <-chan struct{}
	defer func() {
		cancel()
		jobsReviewFindingsWait(t, posted, "cancelled fake POST")
		if loaded != nil {
			jobsReviewFindingsWait(t, loaded, "live refresh shutdown")
		}
	}()
	if !jobsReviewFindingsWait(t, entered, "fake POST start") {
		return
	}
	m := newJobsTabModel(newJobsActions(r.home, r.store, r))
	m.openRun(run, 0)
	done := make(chan struct{})
	loaded = done
	go func() { defer close(done); _ = m.load()() }()
	// Delivery remains blocked until cleanup cancels it. A generous bound avoids
	// a CPU-speed assertion: the refresh must not depend on the POST finishing.
	if !jobsReviewFindingsWait(t, loaded, "live refresh while delivery is in flight") {
		t.Error("status refresh waits for notification delivery's record lock")
	}
}

func TestJobsReviewFindingsScheduleLockedTerminal(t *testing.T) {
	m := jobsScheduleFixture()
	m.rows = m.rows[:1]
	m.rows[0].Approved = true
	run := jobs.Run{ID: "blocked", JobID: m.rows[0].Def.ID(), State: jobs.Stopped, Started: m.now.Add(-49 * time.Hour), Ended: m.now.Add(-48 * time.Hour)}
	m.rows[0].Active, m.rows[0].Last, m.rows[0].History = &run, &run, []jobs.Run{run}
	if !run.HoldsLock() {
		t.Fatal("fixture must hold the job lock")
	}
	if reason := jobsScheduleBlocked(m.rows[0]); reason == "" {
		t.Errorf("NEXT UP promises starts for a blocked run:\n%s", strings.Join(m.schedulePanels(), "\n"))
	}
	run.Accepted = true
	m.rows[0].History = []jobs.Run{run}
	if reason := jobsScheduleBlocked(m.rows[0]); reason != "" {
		t.Errorf("accepted run remains blocked: %s", reason)
	}
}

type jobsReviewFindingsTransport func(*http.Request) (*http.Response, error)

func (f jobsReviewFindingsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type jobsReviewFindingsDeliveryState struct {
	Contents string
	Error    string
}

// This helper is re-executed by the ordering test with inherited supervisor
// descriptors. It replaces HTTP transport, not supervisor/state production code.
func TestJobsReviewFindingsSupervisor(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "_jobs-supervise" {
		return
	}
	id := os.Args[len(os.Args)-1]
	home, store := os.Getenv("PTLN_JOBS_HOME"), os.Getenv("PTLN_JOBS_STORE")
	r := newLocalJobsRunner(home, jobs.Store{Root: store})
	run, err := r.lookup(id)
	jobsTestOK(t, err)
	http.DefaultTransport = jobsReviewFindingsTransport(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			defer req.Body.Close()
		}
		if req.URL.String() != notifyTestURL {
			return nil, fmt.Errorf("unexpected HTTP request: real network is disabled in this fixture")
		}
		b, err := os.ReadFile(filepath.Join(r.stateDir(run.JobID), "current", "agent", "findings.jsonl"))
		seen := jobsReviewFindingsDeliveryState{Contents: string(b)}
		if err != nil {
			seen.Error = err.Error()
		}
		if err := writeJobsJSON(filepath.Join(home, "review-delivery-state.json"), seen); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil
	})
	if err := jobsSuperviseMain(id); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func TestJobsReviewFindingsStateBeforeDelivery(t *testing.T) {
	f := jobsStateFixture(t, jobsStateWrite)
	f.d.Job.Notify = []string{"slack"}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	webhook := filepath.Join(f.home, ".partyline", "notify", "slack-webhook")
	jobsTestOK(t, os.MkdirAll(filepath.Dir(webhook), 0700))
	jobsTestOK(t, os.WriteFile(webhook, []byte(notifyTestURL), 0600))
	exe, err := os.Executable()
	jobsTestOK(t, err)
	wrapper := filepath.Join(f.home, "review-supervisor")
	script := "#!/bin/sh\nexec " + shQuote(exe) + " '-test.run=^TestJobsReviewFindingsSupervisor$' -- \"$@\"\n"
	jobsTestOK(t, os.WriteFile(wrapper, []byte(script), 0700))
	f.r.supervisorExecutable = wrapper
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	run = jobsRunnerWait(t, f.r, run.ID)
	if run.State != jobs.Succeeded || run.StateNote != "updated" || run.DeliveryLabel() != "delivered" {
		t.Fatalf("ordering fixture did not finish normally: %+v", run)
	}
	var seen jobsReviewFindingsDeliveryState
	jobsTestOK(t, readJobsJSON(filepath.Join(f.home, "review-delivery-state.json"), &seen))
	if seen.Contents != "one" || seen.Error != "" {
		t.Fatalf("the POST happened before dedup state was promoted: contents=%q error=%s", seen.Contents, seen.Error)
	}
}
