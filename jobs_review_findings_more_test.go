package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// Values are never exempt; only the named Claude Code flags are.
func TestJobsReviewFindingsMoreCredentialFlagValues(t *testing.T) {
	got := jobsActivitySecrets([]string{"CLAUDE_CODE_SESSION_ATTENDED=1", "CLAUDE_CODE_CHILD_SESSION=1", "PASSWORD=on", "API_KEY=1", "ACCESS_TOKEN=false"})
	if want := []string{"on", "1", "false"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("flag-valued credentials are not redacted: got %q want %q", got, want)
	}
}

func TestJobsReviewFindingsMoreOverviewNextBlocked(t *testing.T) {
	m := jobsOverviewFixture()
	base := m.rows[0]
	blocked, ready := base, base
	blocked.Def.Job.Name, blocked.Next = "blocked-first", m.now.Add(time.Hour)
	run := jobs.Run{ID: "blocked", JobID: blocked.Def.ID(), State: jobs.Stopped, Started: m.now.Add(-25 * time.Hour), Ended: m.now.Add(-24 * time.Hour)}
	blocked.Active, blocked.Last, blocked.History = &run, &run, []jobs.Run{run}
	ready.Def.Job.Name, ready.Next = "runnable-later", m.now.Add(2*time.Hour)
	ready.Active, ready.Last, ready.History = nil, nil, nil
	m.rows = []jobRow{blocked, ready}
	header := strings.Join(m.overviewHeader(), "\n")
	if strings.Contains(header, "blocked-first") || !strings.Contains(header, "next: runnable-later") {
		t.Fatalf("header names an unrunnable job as next: %s", header)
	}
}

func TestJobsReviewFindingsMoreOverviewBudgetSnapshot(t *testing.T) {
	m := jobsOverviewFixture()
	m.rows[0].Def.Job.Limit.Minutes = 1 // edited after the run launched with 30 minutes
	var line string
	for _, l := range m.overviewDetail() {
		if strings.Contains(l, "time used") {
			line = l
		}
	}
	if !strings.Contains(line, " / 30m") {
		t.Fatalf("overview LIVE budget is not the run's own: %q", line)
	}
	m.rows[0].Deadline = time.Time{}
	for _, l := range m.overviewDetail() {
		if strings.Contains(l, "time used") && !strings.Contains(l, " / unavailable") {
			t.Fatalf("missing launch deadline must read unavailable: %q", l)
		}
	}
	// The overlay's case: the live fixture's run with no deadline at all.
	lm := jobsLiveFixture()
	lm.screen, lm.live, lm.deadline = 0, false, time.Time{}
	lm.rows[0].Active, lm.rows[0].Deadline = &lm.run, time.Time{}
	lm.rows[0].Def.Job.Limit.Minutes = 1
	for _, l := range lm.overviewDetail() {
		if strings.Contains(l, "time used") && strings.Contains(l, " / 1m") {
			t.Fatalf("overview applies edited limit to running job: %s", l)
		}
	}
}

func TestJobsReviewFindingsMoreSnapshotSkipsPending(t *testing.T) {
	home := t.TempDir()
	r := newLocalJobsRunner(home, jobs.Store{Root: filepath.Join(home, "runs")})
	for _, state := range []jobs.State{jobs.Running, jobs.Stopped} {
		run := jobs.Run{ID: "snap-" + string(state), JobID: "local:/repo#news", State: state, Started: time.Now(), Notify: &jobs.Delivery{Status: "pending"}}
		jobsTestOK(t, r.store.Save(run))
		dir := r.store.Dir(run.JobID, run.ID)
		jobsTestOK(t, writeJobsJSON(filepath.Join(dir, "supervisor.json"), jobsSupervisor{PID: os.Getpid()}))
		got, err := r.snapshotForJob(run.JobID, run.ID)
		jobsTestOK(t, err)
		if got.Notify.Status != "skipped" {
			t.Errorf("%s: a run that will never deliver shows delivery %q", state, got.Notify.Status)
		}
		saved, err := r.store.Peek(run.JobID, run.ID)
		jobsTestOK(t, err)
		if saved.State != state || saved.Notify.Status != "pending" {
			t.Errorf("%s: the snapshot wrote the record: %+v", state, saved)
		}
	}
}

// jobsTestHostEnv is the environment the test binary inherited, before any t.Setenv.
var jobsTestHostEnv = os.Environ()

// jobsTestHermeticSecrets blanks secret-named variables inherited from the host, so a
// supervisor started by a test redacts only what the test itself set (a host flag such
// as SOME_SESSION=1 would otherwise depend on the developer's shell). Values a test set
// (they differ from the host's) are kept; blank values are never used for redaction.
func jobsTestHermeticSecrets(t *testing.T) {
	t.Helper()
	for _, kv := range jobsTestHostEnv {
		name, value, _ := strings.Cut(kv, "=")
		current, ok := os.LookupEnv(name)
		if !ok || value == "" || current != value {
			continue
		}
		for _, part := range jobsActivitySecretNames {
			if strings.Contains(strings.ToUpper(name), part) {
				t.Setenv(name, "")
				break
			}
		}
	}
}
