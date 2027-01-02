package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

type schedulerFixture struct {
	s      *jobsScheduler
	runner *storeRunner
	def    jobs.Definition
	now    time.Time
	home   string
}

func newSchedulerFixture(t *testing.T, cron, tz string) *schedulerFixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home, repo := t.TempDir(), jobsTestRepo(t)
	store := jobs.Store{Root: filepath.Join(home, ".partyline", "jobs", "runs")}
	runner := &storeRunner{FakeRunner: &jobs.FakeRunner{}, store: store}
	s := newJobsScheduler(home, store, runner)
	runner.Approvals = s.actions.approvals
	j := jobsTestJob("news")
	j.On.Schedule = cron
	jobsTestOK(t, s.actions.Save(repo, j, jobs.Coordination{Mode: jobs.ModeLocalOnly, TZ: tz}))
	d := jobsTestRows(t, s.actions)[0].Def
	jobsTestOK(t, s.actions.Approve(d))
	f := &schedulerFixture{s: s, runner: runner, def: d, home: home, now: time.Date(2026, 11, 27, 6, 59, 0, 0, time.UTC)}
	runner.Now = func() time.Time { return f.now }
	s.post = func(string, string) error { return nil }
	return f
}
func (f *schedulerFixture) step(t *testing.T, now time.Time) {
	t.Helper()
	f.now = now
	jobsTestOK(t, f.s.step(now))
}
func (f *schedulerFixture) history(t *testing.T) []jobs.Run {
	t.Helper()
	h, err := f.s.actions.store.List(f.def.ID())
	jobsTestOK(t, err)
	return h
}

type blockingJobsSchedulerRunner struct {
	jobs.Runner
	entered chan struct{}
	release chan struct{}
}

func (r *blockingJobsSchedulerRunner) Start(ctx context.Context, d jobs.Definition, o jobs.StartOptions) (jobs.Run, error) {
	close(r.entered)
	<-r.release
	return r.Runner.Start(ctx, d, o)
}

type failedJobsSchedulerRunner struct{ jobs.Runner }

func (r failedJobsSchedulerRunner) Start(context.Context, jobs.Definition, jobs.StartOptions) (jobs.Run, error) {
	return jobs.Run{ID: "unsaved-start"}, errors.New("command failed")
}

type noHistoryRefreshRunner struct{ jobs.Runner }

func (r noHistoryRefreshRunner) Get(string) (jobs.Run, error) {
	return jobs.Run{}, errors.New("unexpected runner Get")
}
func (r noHistoryRefreshRunner) List(string) ([]jobs.Run, error) {
	return nil, errors.New("unexpected runner List")
}

func TestJobsScheduler(t *testing.T) {
	t.Run("start error with ID and missing pending record", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		f.s.actions.runner = failedJobsSchedulerRunner{f.runner}
		f.step(t, f.now)
		due := f.now.Add(time.Minute)
		f.step(t, due)
		h := f.history(t)
		if len(h) != 1 || h[0].State != jobs.Missed || !strings.Contains(h[0].Reason, "command failed") {
			t.Fatalf("history: %+v", h)
		}
		state := jobsScheduleState{}
		path := filepath.Join(f.s.actions.dir, "schedule.json")
		jobsTestOK(t, readJobsJSON(path, &state))
		if len(state.Pending) != 0 {
			t.Fatal(state.Pending)
		}
		// Recover a state written by an older scheduler with an unsaved run ID.
		state.Pending = []jobsScheduledRun{{Definition: f.def, Slot: due, RunID: "unsaved-start"}}
		jobsTestOK(t, writeJobsJSON(path, state))
		f.s = newJobsScheduler(f.home, f.s.actions.store, f.runner)
		f.s.post = func(string, string) error { return nil }
		f.step(t, due)
		state = jobsScheduleState{}
		jobsTestOK(t, readJobsJSON(path, &state))
		if len(state.Pending) != 0 {
			t.Fatal(state.Pending)
		}
		f.step(t, due.Add(24*time.Hour))
		if len(f.history(t)) != 2 {
			t.Fatal("recovery blocked later schedules")
		}
	})
	t.Run("local runner partial failure and shared slots", func(t *testing.T) {
		f := newJobsRunnerFixture(t, "exit 0\n")
		s := newJobsScheduler(f.home, f.r.store, nil)
		r := s.actions.runner.(*localJobsRunner)
		r.engineCommand = f.r.engineCommand
		stub := filepath.Join(f.home, "supervisor.sh")
		jobsTestWrite(t, stub, "#!/bin/sh\ndd bs=1 count=1 <&4 >/dev/null 2>&1\nprintf x >&5\n")
		jobsTestOK(t, os.Chmod(stub, 0700))
		r.supervisorExecutable = stub
		j := f.d.Job
		j.On.Schedule = "0 * * * *"
		jobsTestOK(t, s.actions.Save(f.repo, j, f.d.Coordination))
		j.Name = "other"
		jobsTestOK(t, s.actions.Save(f.repo, j, f.d.Coordination))
		rows := jobsTestRows(t, s.actions)
		for _, row := range rows {
			jobsTestOK(t, s.actions.Approve(row.Def))
		}
		now := time.Date(2026, 11, 27, 6, 59, 0, 0, time.UTC)
		s.post = func(string, string) error { return nil }
		jobsTestOK(t, s.step(now))
		// Fail the command construction after Check and run ID allocation.
		calls := 0
		r.engineCommand = func(jobs.Definition) (*exec.Cmd, error) {
			calls++
			if calls == 2 {
				return nil, errors.New("late command failure")
			}
			return exec.Command("/bin/sh", "-c", "exit 0"), nil
		}
		// Pause the other job so command invocation order is deterministic.
		jobsTestOK(t, s.actions.SetPaused(rows[1].Def.ID(), true))
		jobsTestOK(t, s.step(now.Add(time.Minute)))
		history, err := r.List(rows[0].Def.ID())
		jobsTestOK(t, err)
		if calls != 2 || len(history) != 1 || history[0].State != jobs.Missed || !strings.Contains(history[0].Reason, "late command failure") {
			t.Fatalf("calls=%d history=%+v", calls, history)
		}
		// Prepare leaves a directory with an ID but no run record on that failure.
		dirs, err := os.ReadDir(filepath.Dir(r.store.Dir(rows[0].Def.ID(), "unused")))
		jobsTestOK(t, err)
		if len(dirs) != 2 {
			t.Fatalf("expected unsaved ID directory and missed record: %v", dirs)
		}
		jobsTestOK(t, s.actions.SetPaused(rows[1].Def.ID(), false))
		r.engineCommand = f.r.engineCommand
		jobsTestOK(t, s.step(now.Add(4*time.Hour)))
		ids := map[string]bool{}
		for _, row := range rows {
			history, err := r.List(row.Def.ID())
			jobsTestOK(t, err)
			missed := 0
			for _, run := range history {
				if run.JobID != row.Def.ID() {
					t.Fatalf("wrong job: %+v", run)
				}
				if ids[run.ID] {
					t.Fatalf("duplicate ID: %s", run.ID)
				}
				ids[run.ID] = true
				got, err := r.Get(run.ID)
				jobsTestOK(t, err)
				if got.JobID != row.Def.ID() {
					t.Fatalf("lookup returned wrong job: %+v", got)
				}
				if run.State == jobs.Missed {
					missed++
				}
			}
			if missed < 2 {
				t.Fatalf("history: %+v", history)
			}
		}
		// A fresh scheduler must process the successfully dispatched stub runs.
		fresh := newJobsScheduler(f.home, r.store, nil)
		fresh.post = s.post
		jobsTestOK(t, fresh.step(now.Add(4*time.Hour)))
	})

	t.Run("terminal history is read without runner refresh", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		f.step(t, f.now)
		due := f.now.Add(time.Minute)
		f.step(t, due)
		run := f.history(t)[0]
		_, err := f.runner.Finish(run.ID, "x", jobs.Result{Token: "x", Status: jobs.Succeeded})
		jobsTestOK(t, err)
		f.s.actions.runner = noHistoryRefreshRunner{f.runner}
		f.step(t, due.Add(time.Minute))
		// Due-slot lock checks must also read terminal history directly.
		f.step(t, due.Add(24*time.Hour))
		if len(f.history(t)) != 2 {
			t.Fatal("next run did not start")
		}
	})
	t.Run("compact completion duration", func(t *testing.T) {
		for _, tc := range []struct {
			d    time.Duration
			want string
		}{
			{4 * time.Minute, "4m"}, {65 * time.Minute, "1h5m"}, {-time.Minute, "0m"},
		} {
			p := jobsScheduledRun{Slot: time.Now()}
			run := jobs.Run{Started: p.Slot, Ended: p.Slot.Add(tc.d)}
			if got := jobsCompletionNote(p, run); !strings.HasSuffix(got, " · "+tc.want) {
				t.Fatal(got)
			}
		}
	})

	t.Run("due instant and restart", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		f.step(t, f.now)
		if len(f.history(t)) != 0 {
			t.Fatal("fired early")
		}
		due := f.now.Add(time.Minute)
		f.step(t, due)
		f.step(t, due)
		f.s = newJobsScheduler(f.home, f.s.actions.store, f.runner)
		f.s.post = func(string, string) error { return nil }
		f.step(t, due.Add(time.Second))
		h := f.history(t)
		if len(h) != 1 || h[0].Slot != jobsSlot(due) {
			t.Fatalf("history: %+v", h)
		}
	})
	t.Run("latest catchup and old slots visible", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 * * * *", "UTC")
		f.step(t, f.now)
		f.step(t, time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC))
		h := f.history(t)
		missed, running := 0, 0
		for _, r := range h {
			if r.State == jobs.Missed {
				missed++
			}
			if r.State == jobs.Running {
				running++
				if r.Slot != "schedule 2026-11-27T10:00:00Z" {
					t.Fatal(r)
				}
			}
		}
		if missed != 3 || running != 1 {
			t.Fatalf("history: %+v", h)
		}
	})
	t.Run("outside default catchup", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		f.step(t, f.now)
		f.step(t, f.now.Add(7*time.Hour))
		h := f.history(t)
		if len(h) != 1 || h[0].State != jobs.Missed || h[0].Reason != "outside catchup window" {
			t.Fatalf("history: %+v", h)
		}
	})
	t.Run("held locks including unverified stop", func(t *testing.T) {
		for _, stop := range []bool{false, true} {
			t.Run(map[bool]string{false: "running", true: "unverified"}[stop], func(t *testing.T) {
				f := newSchedulerFixture(t, "0 7 * * *", "UTC")
				f.step(t, f.now)
				run, err := f.runner.Start(context.Background(), f.def, jobs.StartOptions{})
				jobsTestOK(t, err)
				if stop {
					f.runner.Leftover = []jobs.Process{{PID: 123}}
					_, err = f.runner.Stop(context.Background(), run.ID)
					jobsTestOK(t, err)
				}
				f.step(t, f.now.Add(time.Minute))
				h := f.history(t)
				found := false
				for _, r := range h {
					if r.State == jobs.Missed && strings.HasPrefix(r.Reason, "previous run "+run.ID+" ") {
						found = true
					}
				}
				if !found {
					t.Fatalf("history: %+v", h)
				}
			})
		}
	})
	t.Run("paused unapproved invalid", func(t *testing.T) {
		for _, kind := range []string{"paused", "unapproved", "invalid"} {
			t.Run(kind, func(t *testing.T) {
				f := newSchedulerFixture(t, "0 7 * * *", "UTC")
				f.step(t, f.now)
				switch kind {
				case "paused":
					jobsTestOK(t, f.s.actions.SetPaused(f.def.ID(), true))
				case "unapproved":
					jobsTestOK(t, f.s.actions.Revoke(f.def.ID()))
				case "invalid":
					jobsTestWrite(t, jobsYAMLPath(jobsTestRows(t, f.s.actions)[0].Repo), "jobs: [broken]")
				}
				f.step(t, f.now.Add(time.Minute))
				if len(f.history(t)) != 0 {
					t.Fatal("disabled job fired")
				}
			})
		}
	})
	t.Run("DST skip and repeat", func(t *testing.T) {
		for _, tc := range []struct{ cron, after, want string }{
			{"30 2 * * *", "2026-03-08T08:00:00Z", "2026-03-09T09:30:00Z"},
			{"30 1 * * *", "2026-11-01T07:00:00Z", "2026-11-01T08:30:00Z"},
			{"30 1 * * *", "2026-11-01T08:30:00Z", "2026-11-02T09:30:00Z"},
			{"30 1 * * *", "2026-11-01T09:00:00Z", "2026-11-02T09:30:00Z"},
		} {
			after, _ := time.Parse(time.RFC3339, tc.after)
			got := nextJobsRun(tc.cron, "America/Los_Angeles", after)
			if got.UTC().Format(time.RFC3339) != tc.want {
				t.Fatalf("after %s: %s want %s", tc.after, got, tc.want)
			}
		}
	})
	t.Run("completion posts one room note across restart", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		t.Setenv("HOME", f.home)
		f.s.post = postJobsRoomNote
		f.step(t, f.now)
		f.step(t, f.now.Add(time.Minute))
		h := f.history(t)
		if len(h) != 1 {
			t.Fatal(h)
		}
		f.now = f.now.Add(4 * time.Minute)
		_, err := f.runner.Finish(h[0].ID, "token", jobs.Result{Token: "token", Status: jobs.Succeeded, Summary: "one\nline"})
		jobsTestOK(t, err)
		// Exercise the crash window: post succeeded, schedule acknowledgement did not.
		p := jobsScheduledRun{Definition: f.def, Slot: h[0].Started}
		done, err := f.runner.Get(h[0].ID)
		jobsTestOK(t, err)
		jobsTestOK(t, postJobsRoomNote(done.ID, jobsCompletionNote(p, done)))
		f.s = newJobsScheduler(f.home, f.s.actions.store, f.runner)
		f.step(t, f.now)
		f.step(t, f.now)
		msgs := readChat()
		if len(msgs) != 1 || !msgs[0].Note || msgs[0].From != "partyline" || !strings.Contains(msgs[0].Text, "one line · 4m") {
			t.Fatalf("messages: %+v", msgs)
		}
	})
	t.Run("interrupted claim is visible and never retried", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		due := f.now.Add(time.Minute)
		state := jobsScheduleState{Cursors: map[string]time.Time{f.def.ID(): due}, Pending: []jobsScheduledRun{{Definition: f.def, Slot: due}}}
		jobsTestOK(t, writeJobsJSON(filepath.Join(f.s.actions.dir, "schedule.json"), state))
		f.step(t, due)
		f.step(t, due)
		h := f.history(t)
		if len(h) != 1 || h[0].State != jobs.Missed {
			t.Fatal(h)
		}
	})
	t.Run("long gap drains in bounded batches", func(t *testing.T) {
		f := newSchedulerFixture(t, "* * * * *", "UTC")
		f.step(t, f.now)
		// Complete the baseline run, allowing the latest slot to start.
		h := f.history(t)
		_, err := f.runner.Finish(h[0].ID, "x", jobs.Result{Token: "x", Status: jobs.Succeeded})
		jobsTestOK(t, err)
		end := f.now.Add(300 * time.Minute)
		f.step(t, end)
		f.step(t, end)
		h = f.history(t)
		missed := 0
		for _, r := range h {
			if r.State == jobs.Missed {
				missed++
			}
		}
		if len(h) != 301 || missed != 299 {
			t.Fatalf("runs=%d missed=%d", len(h), missed)
		}
	})
	t.Run("dispatch checks current policy and definition", func(t *testing.T) {
		for _, change := range []string{"pause", "revoke", "prompt", "yaml", "delete"} {
			t.Run(change, func(t *testing.T) {
				f := newSchedulerFixture(t, "0 7 * * *", "UTC")
				jobsTestOK(t, f.s.reload())
				repo := f.s.rows[0].Repo
				switch change {
				case "pause":
					jobsTestOK(t, f.s.actions.SetPaused(f.def.ID(), true))
				case "revoke":
					jobsTestOK(t, f.s.actions.Revoke(f.def.ID()))
				case "prompt":
					jobsTestWrite(t, filepath.Join(repo, "prompt.md"), "changed prompt")
				case "yaml":
					j := f.def.Job
					j.On.Schedule = "0 8 * * *"
					jobsTestOK(t, f.s.actions.Save(repo, j, f.def.Coordination))
				case "delete":
					jobsTestOK(t, f.s.actions.Delete(repo, f.def.Job.Name))
				}
				if _, err := f.s.start(jobsScheduledRun{Definition: f.def, Slot: f.now}); err == nil {
					t.Fatal("stale dispatch was accepted")
				}
				if len(f.history(t)) != 0 {
					t.Fatal("stale job ran")
				}
			})
		}
	})
	t.Run("blocked start never blocks tick", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		f.step(t, f.now)
		blocked := &blockingJobsSchedulerRunner{Runner: f.runner, entered: make(chan struct{}), release: make(chan struct{})}
		f.s.actions.runner = blocked
		f.now = f.now.Add(time.Minute)
		returned := make(chan struct{})
		go func() { f.s.tick(f.now); close(returned) }()
		select {
		case <-returned:
		case <-time.After(time.Second):
			t.Fatal("tick blocked")
		}
		select {
		case <-blocked.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("start not called")
		}
		f.s.tick(f.now)
		close(blocked.release)
		deadline := time.Now().Add(5 * time.Second)
		for f.s.busy.Load() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if f.s.busy.Load() {
			t.Fatal("worker did not finish")
		}
		if len(f.history(t)) != 1 {
			t.Fatal("duplicate or absent run")
		}
	})
	t.Run("custom catchup", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 7 * * *", "UTC")
		repo := jobsTestRows(t, f.s.actions)[0].Repo
		j := f.def.Job
		j.Catchup = "10m"
		jobsTestOK(t, f.s.actions.Save(repo, j, f.def.Coordination))
		f.def = jobsTestRows(t, f.s.actions)[0].Def
		jobsTestOK(t, f.s.actions.Approve(f.def))
		f.step(t, f.now)
		f.step(t, f.now.Add(12*time.Minute))
		h := f.history(t)
		if len(h) != 1 || h[0].State != jobs.Missed {
			t.Fatal(h)
		}
	})
	t.Run("DST slots through scheduler", func(t *testing.T) {
		f := newSchedulerFixture(t, "30 1 * * *", "America/Los_Angeles")
		before := time.Date(2026, 11, 1, 8, 29, 0, 0, time.UTC)
		f.step(t, before)
		f.step(t, before.Add(time.Minute))
		h := f.history(t)
		if len(h) != 1 {
			t.Fatal(h)
		}
		_, err := f.runner.Finish(h[0].ID, "x", jobs.Result{Token: "x", Status: jobs.Succeeded})
		jobsTestOK(t, err)
		f.step(t, before.Add(61*time.Minute))
		if len(f.history(t)) != 1 {
			t.Fatal("repeated DST wall time fired twice")
		}
		g := newSchedulerFixture(t, "30 2 * * *", "America/Los_Angeles")
		before = time.Date(2026, 3, 8, 9, 59, 0, 0, time.UTC)
		g.step(t, before)
		g.step(t, before.Add(2*time.Hour))
		if len(g.history(t)) != 0 {
			t.Fatal("nonexistent DST wall time fired")
		}
	})

	t.Run("held lock labels every missed slot", func(t *testing.T) {
		f := newSchedulerFixture(t, "0 * * * *", "UTC")
		f.step(t, f.now)
		_, err := f.runner.Start(context.Background(), f.def, jobs.StartOptions{})
		jobsTestOK(t, err)
		f.step(t, f.now.Add(3*time.Hour))
		missed := 0
		for _, r := range f.history(t) {
			if r.State == jobs.Missed {
				missed++
				if r.Reason != "previous run run-1 is still running" {
					t.Fatal(r)
				}
			}
		}
		if missed != 3 {
			t.Fatalf("missed=%d", missed)
		}
	})

}
