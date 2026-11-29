package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// storeRunner gives UI and CLI tests the same durable source of history as the
// real runner. All mutating fake-runner methods save their returned state.
type storeRunner struct {
	*jobs.FakeRunner
	store jobs.Store
}

func (r *storeRunner) save(run jobs.Run, err error) (jobs.Run, error) {
	if err == nil {
		err = r.store.Save(run)
	}
	return run, err
}
func (r *storeRunner) Start(ctx context.Context, d jobs.Definition, o jobs.StartOptions) (jobs.Run, error) {
	return r.save(r.FakeRunner.Start(ctx, d, o))
}
func (r *storeRunner) Stop(ctx context.Context, id string) (jobs.Run, error) {
	return r.save(r.FakeRunner.Stop(ctx, id))
}
func (r *storeRunner) Accept(id string) (jobs.Run, error) { return r.save(r.FakeRunner.Accept(id)) }
func (r *storeRunner) Finish(id, token string, result jobs.Result) (jobs.Run, error) {
	return r.save(r.FakeRunner.Finish(id, token, result))
}

func jobsTestRepo(t *testing.T) string {
	t.Helper()
	// Fixture Git commands must not read the person's config, which can also be
	// inaccessible when the test suite runs inside an isolated check.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo, err := filepath.EvalSymlinks(t.TempDir())
	jobsTestOK(t, err)
	if out, err := exec.Command("git", "init", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", out, err)
	}
	jobsTestWrite(t, filepath.Join(repo, "prompt.md"), "first prompt")
	return repo
}
func jobsTestWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
func jobsTestOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func jobsTestRows(t *testing.T, a jobsActions) []jobRow {
	t.Helper()
	rows, err := a.Rows()
	jobsTestOK(t, err)
	return rows
}
func jobsTestJob(name string) jobs.Job {
	return jobs.Job{Name: name, Engine: "codex", Prompt: "prompt.md", On: jobs.Trigger{Schedule: "0 7 * * *"}}
}
func jobsTestCoord() jobs.Coordination {
	return jobs.Coordination{Mode: jobs.ModeLocalOnly, TZ: "America/Edmonton"}
}

func TestJobsActions(t *testing.T) {
	// Fixtures and service Git reads must not depend on host configuration,
	// which may be inaccessible in the isolated check environment.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	t.Run("round trip registration approval pause deletion", func(t *testing.T) {
		home, repo, repo2 := t.TempDir(), jobsTestRepo(t), jobsTestRepo(t)
		store := jobs.Store{Root: t.TempDir()}
		// Persistence tests do not depend on installed engines or their capability matrix.
		a := newJobsActions(home, store, &jobs.FakeRunner{})
		jobsTestOK(t, a.Save(repo, jobsTestJob("news"), jobsTestCoord()))
		jobsTestOK(t, a.Save(repo, jobsTestJob("other"), jobsTestCoord()))
		jobsTestOK(t, a.Save(repo2, jobsTestJob("second-repo"), jobsTestCoord()))
		rows := jobsTestRows(t, a)
		if len(rows) != 3 {
			t.Fatalf("rows: %+v", rows)
		}
		var d jobs.Definition
		for _, row := range rows {
			if row.Repo == repo && row.Def.Job.Name == "news" {
				d = row.Def
				if row.Trigger != "daily 07:00" || row.Next.IsZero() {
					t.Fatalf("row: %+v", row)
				}
			}
		}
		if d.RepoID != "local:"+repo {
			t.Fatalf("local ID: %q rows: %+v repo: %q", d.RepoID, rows, repo)
		}
		jobsTestOK(t, a.Approve(d))
		jobsTestOK(t, a.SetPaused(d.ID(), true))
		a = newJobsActions(home, store, nil)
		for _, row := range jobsTestRows(t, a) {
			if row.Def.ID() == d.ID() && (!row.Approved || !row.Paused || !row.Next.IsZero()) {
				t.Fatalf("persisted row: %+v", row)
			}
		}
		jobsTestWrite(t, filepath.Join(repo, "prompt.md"), "changed prompt")
		for _, row := range jobsTestRows(t, a) {
			if row.Def.ID() == d.ID() && row.Approved {
				t.Fatal("changed prompt remained approved")
			}
		}
		jobsTestOK(t, a.SetPaused(d.ID(), false))
		jobsTestOK(t, a.Revoke(d.ID()))
		edited := jobsTestJob("news")
		edited.Engine = "claude"
		jobsTestOK(t, a.Save(repo, edited, jobsTestCoord()))
		rows = jobsTestRows(t, newJobsActions(home, store, nil))
		if len(rows) != 3 {
			t.Fatal("save dropped other jobs")
		}
		for _, row := range rows {
			if row.Def.ID() == d.ID() && (row.Def.Job.Engine != "claude" || row.Paused || row.Approved) {
				t.Fatalf("edited row: %+v", row)
			}
		}
		jobsTestOK(t, a.Delete(repo, "news"))
		if len(jobsTestRows(t, a)) != 2 {
			t.Fatal("delete did not preserve siblings")
		}
	})
	t.Run("invalid writes nothing and missing prompt is a row problem", func(t *testing.T) {
		home, repo := t.TempDir(), jobsTestRepo(t)
		a := newJobsActions(home, jobs.Store{Root: t.TempDir()}, nil)
		jobsTestOK(t, a.Save(repo, jobsTestJob("good"), jobsTestCoord()))
		before, err := os.ReadFile(jobsYAMLPath(repo))
		jobsTestOK(t, err)
		bad := jobsTestJob("bad")
		bad.Engine = "invalid"
		if err := a.Save(repo, bad, jobsTestCoord()); err == nil {
			t.Fatal("accepted invalid engine")
		}
		after, err := os.ReadFile(jobsYAMLPath(repo))
		jobsTestOK(t, err)
		if string(before) != string(after) {
			t.Fatal("invalid save wrote YAML")
		}
		bad.Engine = "codex"
		bad.Prompt = "missing.md"
		if err := a.Save(repo, bad, jobsTestCoord()); err == nil {
			t.Fatal("accepted missing prompt")
		}
		after, err = os.ReadFile(jobsYAMLPath(repo))
		jobsTestOK(t, err)
		if string(before) != string(after) {
			t.Fatal("missing prompt save wrote YAML")
		}
		jobsTestOK(t, os.Remove(filepath.Join(repo, "prompt.md")))
		rows := jobsTestRows(t, a)
		if len(rows) != 1 || len(rows[0].Problems) == 0 || !reflect.DeepEqual(rows[0].Def, jobs.Definition{}) || !rows[0].Next.IsZero() {
			t.Fatalf("missing prompt: %+v", rows)
		}
	})
	t.Run("history and lock come only from store", func(t *testing.T) {
		home, repo := t.TempDir(), jobsTestRepo(t)
		store := jobs.Store{Root: t.TempDir()}
		approvals := &fileJobsApprovals{path: filepath.Join(home, ".partyline", "jobs", "approved.json")}
		now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		runner := &storeRunner{FakeRunner: &jobs.FakeRunner{Approvals: approvals, Now: func() time.Time { now = now.Add(time.Minute); return now }}, store: store}
		a := newJobsActions(home, store, runner)
		jobsTestOK(t, a.Save(repo, jobsTestJob("news"), jobsTestCoord()))
		d := jobsTestRows(t, a)[0].Def
		jobsTestOK(t, a.Approve(d))
		if a.Runner() != runner {
			t.Fatal("runner not injected")
		}
		run, err := runner.Start(context.Background(), d, jobs.StartOptions{})
		jobsTestOK(t, err)
		row := jobsTestRows(t, a)[0]
		if row.Last == nil || row.Active == nil || row.Active.ID != run.ID {
			t.Fatalf("running row: %+v", row)
		}
		_, err = runner.Finish(run.ID, "token", jobs.Result{Token: "token", Status: jobs.Succeeded})
		jobsTestOK(t, err)
		run2, err := runner.Start(context.Background(), d, jobs.StartOptions{})
		jobsTestOK(t, err)
		runner.Leftover = []jobs.Process{{PID: 123, Command: "leftover"}}
		_, err = runner.Stop(context.Background(), run2.ID)
		jobsTestOK(t, err)
		// A fresh adapter with no runner still sees the lock and history.
		fresh := newJobsActions(home, store, nil)
		row = jobsTestRows(t, fresh)[0]
		if row.Active == nil || row.Active.State != jobs.Stopped {
			t.Fatal("lost unverified stop lock")
		}
		_, err = runner.Accept(run2.ID)
		jobsTestOK(t, err)
		history, err := fresh.History(d.ID())
		jobsTestOK(t, err)
		if len(history) != 2 || history[0].ID != run2.ID || !history[0].Accepted || history[1].State != jobs.Succeeded {
			t.Fatalf("history: %+v", history)
		}
		if jobsTestRows(t, fresh)[0].Active != nil {
			t.Fatal("accepted run holds lock")
		}
		// Store-only records cannot be supplied by FakeRunner.List.
		jobsTestOK(t, store.Save(jobs.Run{ID: "external", JobID: d.ID(), State: jobs.Missed, Started: now.Add(time.Hour)}))
		history, err = a.History(d.ID())
		jobsTestOK(t, err)
		if len(history) != 3 || history[0].ID != "external" {
			t.Fatalf("not Store history: %+v", history)
		}
	})
	t.Run("serialized saves preserve other entries and metadata", func(t *testing.T) {
		repo, home := jobsTestRepo(t), t.TempDir()
		jobsTestOK(t, os.MkdirAll(filepath.Dir(jobsYAMLPath(repo)), 0700))
		jobsTestWrite(t, jobsYAMLPath(repo), `# hand-written jobs
coordination:
  mode: local-only
  tz: America/Edmonton
jobs:
  original: # keep this comment
    engine: codex
    prompt: prompt.md
    limit: {minutes: 12}
    on: {event: loop.accepted}
`)
		const count = 8
		var wg sync.WaitGroup
		errs := make(chan error, count)
		for i := 0; i < count; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs <- newJobsActions(home, jobs.Store{Root: t.TempDir()}, nil).Save(repo, jobsTestJob(fmt.Sprintf("job-%d", i)), jobsTestCoord())
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			jobsTestOK(t, err)
		}
		a := newJobsActions(home, jobs.Store{Root: t.TempDir()}, nil)
		rows := jobsTestRows(t, a)
		if len(rows) != count+1 {
			t.Fatalf("concurrent saves lost entries: %d", len(rows))
		}
		if rows[0].Def.Job.Name != "original" || rows[0].Def.Job.Limit.Minutes != 12 || rows[0].Trigger != "loop.accepted" {
			t.Fatalf("changed sibling: %+v", rows[0])
		}
		b, err := os.ReadFile(jobsYAMLPath(repo))
		jobsTestOK(t, err)
		if !strings.Contains(string(b), "# keep this comment") || !strings.Contains(string(b), "# hand-written jobs") {
			t.Fatal("save lost comments")
		}
	})
	t.Run("remote identity and coordination revoke approval", func(t *testing.T) {
		home, repo := t.TempDir(), jobsTestRepo(t)
		if out, err := exec.Command("git", "-C", repo, "config", "remote.origin.url", "git@github.com:owner/repo.git").CombinedOutput(); err != nil {
			t.Fatalf("configure remote: %s %v", out, err)
		}
		a := newJobsActions(home, jobs.Store{Root: t.TempDir()}, &jobs.FakeRunner{})
		jobsTestOK(t, a.Save(repo, jobsTestJob("news"), jobsTestCoord()))
		d := jobsTestRows(t, a)[0].Def
		if d.RepoID != "github.com/owner/repo" {
			t.Fatalf("remote identity: %q", d.RepoID)
		}
		jobsTestOK(t, a.Approve(d))
		if !jobsTestRows(t, a)[0].Approved {
			t.Fatal("approval not saved")
		}
		c := jobsTestCoord()
		c.TZ = "UTC"
		jobsTestOK(t, a.Save(repo, jobsTestJob("news"), c))
		if jobsTestRows(t, a)[0].Approved {
			t.Fatal("coordination change retained approval")
		}
		jobsTestOK(t, a.Approve(jobsTestRows(t, a)[0].Def))
		jobsTestOK(t, a.Revoke(d.ID()))
		if jobsTestRows(t, newJobsActions(home, jobs.Store{Root: t.TempDir()}, nil))[0].Approved {
			t.Fatal("revoke did not persist")
		}
	})
	t.Run("first invalid save and escaping prompt leave no job file", func(t *testing.T) {
		home, repo := t.TempDir(), jobsTestRepo(t)
		a := newJobsActions(home, jobs.Store{Root: t.TempDir()}, nil)
		j := jobsTestJob("invalid")
		j.On.Schedule = "bad cron"
		if err := a.Save(repo, j, jobsTestCoord()); err == nil {
			t.Fatal("invalid cron saved")
		}
		outside := filepath.Join(t.TempDir(), "outside.md")
		jobsTestWrite(t, outside, "outside")
		jobsTestOK(t, os.Symlink(outside, filepath.Join(repo, "escape.md")))
		j = jobsTestJob("escape")
		j.Prompt = "escape.md"
		if err := a.Save(repo, j, jobsTestCoord()); err == nil {
			t.Fatal("escaping prompt saved")
		}
		for _, path := range []string{jobsYAMLPath(repo), filepath.Join(home, ".partyline", "jobs", "repos.json")} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("invalid save created %s: %v", path, err)
			}
		}
	})

	t.Run("DST schedules", func(t *testing.T) {
		cases := []struct{ expr, after, want string }{
			{"30 2 * * *", "2025-03-09T08:00:00Z", "2025-03-10T08:30:00Z"},
			{"30 1 * * *", "2025-11-02T06:00:00Z", "2025-11-02T07:30:00Z"},
			{"30 1 * * *", "2025-11-02T07:30:00Z", "2025-11-03T08:30:00Z"},
			{"30 1 * * *", "2025-11-02T08:00:00Z", "2025-11-03T08:30:00Z"},
			{"*/15 7-8 * * 1-5", "2025-11-03T14:01:00Z", "2025-11-03T14:15:00Z"},
			{"0 7 1 * 1", "2025-11-03T14:00:00Z", "2025-11-10T14:00:00Z"},
			{"0 7 29 2 *", "2097-03-01T00:00:00Z", "2104-02-29T07:00:00Z"},
		}
		for _, tc := range cases {
			after, err := time.Parse(time.RFC3339, tc.after)
			jobsTestOK(t, err)
			tz := "America/Edmonton"
			if strings.HasPrefix(tc.after, "2097") {
				tz = "UTC"
			}
			got := nextJobsRun(tc.expr, tz, after)
			if got.UTC().Format(time.RFC3339) != tc.want {
				t.Errorf("%s after %s: got %s want %s", tc.expr, tc.after, got, tc.want)
			}
		}
	})
	t.Run("event no next and invalid sibling remains visible", func(t *testing.T) {
		repo := jobsTestRepo(t)
		a := newJobsActions(t.TempDir(), jobs.Store{Root: t.TempDir()}, nil)
		j := jobsTestJob("event")
		j.On = jobs.Trigger{Event: "loop.accepted"}
		jobsTestOK(t, a.Save(repo, j, jobsTestCoord()))
		row := jobsTestRows(t, a)[0]
		if !row.Next.IsZero() || row.Trigger != "loop.accepted" {
			t.Fatalf("event row: %+v", row)
		}
		jobsTestWrite(t, jobsYAMLPath(repo), `coordination:
  mode: local-only
  tz: America/Edmonton
jobs:
  event:
    engine: codex
    prompt: prompt.md
    on: {event: loop.accepted}
  broken:
    engine: [invalid]
    prompt: prompt.md
`)
		rows := jobsTestRows(t, a)
		if len(rows) != 2 || len(rows[0].Problems) != 0 || len(rows[1].Problems) == 0 {
			t.Fatalf("invalid sibling: %+v", rows)
		}
		if !strings.Contains(rows[1].Problems[0], "broken") {
			t.Fatal("problem lacks name")
		}
		jobsTestOK(t, a.Delete(repo, "broken"))
	})
}
