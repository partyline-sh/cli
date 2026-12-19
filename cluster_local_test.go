package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

func TestClusterLocalSchedulesRequireExplicitCoordinatorImage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PARTYLINE_SERVICE_ROOT", home)
	n, err := localCluster()
	jobsTestOK(t, err)
	image := "fixture@sha256:" + strings.Repeat("1", 64)
	pin := func(s string) { jobsTestOK(t, writeJobsJSON(filepath.Join(n.dir, "linux-image.json"), s)) }
	pin(image)
	if n.localScheduleImage() != "" || n.localSchedulesEnabled() {
		t.Fatal("non-coordinator accepted")
	}
	jobsTestOK(t, writeJobsJSON(filepath.Join(n.dir, "coordinator.json"), struct{}{}))
	if n.localSchedulesEnabled() {
		t.Fatal("scheduling enabled implicitly")
	}
	jobsTestOK(t, writeJobsJSON(filepath.Join(n.dir, "local-schedules.json"), image))
	if !n.localSchedulesEnabled() {
		t.Fatal("explicit pin rejected")
	}
	pin("fixture@sha256:" + strings.Repeat("2", 64))
	if n.localSchedulesEnabled() {
		t.Fatal("image change silently accepted")
	}
	pin(image)
	t.Setenv("PARTYLINE_SERVICE_ROOT", t.TempDir())
	if n.localSchedulesEnabled() {
		t.Fatal("accepted outside service profile")
	}
	t.Setenv("PARTYLINE_SERVICE_ROOT", home)
	jobsTestOK(t, n.localSchedulesCLI([]string{"disable"}, io.Discard))
	if n.localSchedulesEnabled() {
		t.Fatal("disable ignored")
	}
}

func TestClusterLocalStateScheduleRestartAndDelivery(t *testing.T) {
	f := jobsStateFixture(t, `test "$(cat "$PTLN_JOB_STATE_IN/agent/previous")" = prior || exit 9
test "$(cat "$PTLN_JOB_STATE_IN/human/feedback")" = retain || exit 10
`+jobsStateWrite)
	s := newJobsScheduler(f.home, f.r.store, f.r)
	f.d.Job.Notify = []string{"slack"}
	jobsTestOK(t, s.actions.Save(f.repo, f.d.Job, f.d.Coordination))
	rows := jobsTestRows(t, s.actions)
	if len(rows) != 1 {
		t.Fatal(len(rows))
	}
	d := rows[0].Def
	jobsTestOK(t, s.actions.Approve(d))
	jobsTestOK(t, f.r.withState(d.ID(), io.Discard, func(dir string) error {
		jobsTestWrite(t, filepath.Join(dir, "current", "agent", "previous"), "prior")
		jobsTestWrite(t, filepath.Join(dir, "current", "human", "feedback"), "retain")
		return nil
	}))
	webhook := filepath.Join(f.home, ".partyline", "notify", "slack-webhook")
	jobsTestOK(t, os.MkdirAll(filepath.Dir(webhook), 0700))
	jobsTestWrite(t, webhook, notifyTestURL)
	exe, err := os.Executable()
	jobsTestOK(t, err)
	wrapper := filepath.Join(f.home, "fixture-supervisor")
	jobsTestOK(t, os.WriteFile(wrapper, []byte("#!/bin/sh\nexec "+shQuote(exe)+" '-test.run=^TestJobsReviewFindingsSupervisor$' -- \"$@\"\n"), 0700))
	f.r.supervisorExecutable = wrapper
	before := time.Date(2026, 12, 4, 13, 59, 0, 0, time.UTC)
	slot := nextJobsRun(d.Job.On.Schedule, d.Coordination.TZ, before)
	jobsTestOK(t, s.step(slot.Add(-time.Minute)))
	jobsTestOK(t, s.step(slot))
	runs, err := f.r.store.List(d.ID())
	jobsTestOK(t, err)
	if len(runs) != 1 {
		t.Fatalf("runs %d", len(runs))
	}
	run := jobsRunnerWait(t, f.r, runs[0].ID)
	if run.State != jobs.Succeeded || run.StateNote != "updated" || run.DeliveryLabel() != "delivered" {
		t.Fatalf("state %s, promote %s, delivery %s, reason %s", run.State, run.StateNote, run.DeliveryLabel(), run.Reason)
	}
	var seen jobsReviewFindingsDeliveryState
	jobsTestOK(t, readJobsJSON(filepath.Join(f.home, "review-delivery-state.json"), &seen))
	if seen.Contents != "one" || seen.Error != "" {
		t.Fatal("delivery before promotion")
	}
	if mustRead(t, filepath.Join(f.r.stateDir(d.ID()), "current", "human", "feedback")) != "retain" {
		t.Fatal("lost feedback")
	}
	restarted := newJobsScheduler(f.home, f.r.store, f.r)
	restarted.post = func(string, string) error { return nil }
	jobsTestOK(t, restarted.step(slot.Add(time.Minute)))
	runs, err = f.r.store.List(d.ID())
	jobsTestOK(t, err)
	if len(runs) != 1 {
		t.Fatalf("replayed slot: %d runs", len(runs))
	}
	if d.Coordination.Mode != jobs.ModeLocalOnly || !d.Job.State {
		t.Fatal("fixture lost local state")
	}
}
