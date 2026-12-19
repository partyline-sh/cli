package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/clispec"
	"partyline.sh/partyline/internal/jobs"
)

func TestJobsCLI(t *testing.T) {
	jobsTestSandboxAvailable(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	setup := func(t *testing.T) (*jobsCLI, *storeRunner, *bytes.Buffer) {
		home, repo := t.TempDir(), jobsTestRepo(t)
		store := jobs.Store{Root: t.TempDir()}
		approvals := &fileJobsApprovals{path: filepath.Join(home, ".partyline", "jobs", "approved.json")}
		runner := &storeRunner{FakeRunner: &jobs.FakeRunner{Approvals: approvals}, store: store}
		out := new(bytes.Buffer)
		return &jobsCLI{actions: newJobsActions(home, store, runner), repo: repo, in: strings.NewReader(""), out: out, getenv: os.Getenv}, runner, out
	}
	invoke := func(t *testing.T, c *jobsCLI, args ...string) { t.Helper(); jobsTestOK(t, c.run(args)) }
	t.Run("add list approve run log show pause resume stop accept remove", func(t *testing.T) {
		c, r, out := setup(t)
		c.in = strings.NewReader("news\nprompt.md\ndaily\ncodex\nwrite-worktree,network\nlocal-only\nUTC\n")
		invoke(t, c, "add")
		if !strings.Contains(out.String(), "+++ b/.partyline/jobs.yaml") || !strings.Contains(out.String(), "+    news:") {
			t.Fatalf("diff: %s", out)
		}
		out.Reset()
		invoke(t, c)
		for _, want := range []string{"news", "daily 07:00", "APPROVED HERE", "PAUSED HERE", "false"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("list missing %q: %s", want, out)
			}
		}
		if err := c.run([]string{"run", "news"}); err == nil {
			t.Fatal("unapproved run allowed")
		}
		out.Reset()
		invoke(t, c, "approve", "news")
		d := jobsTestRows(t, c.actions)[0].Def
		if !strings.Contains(out.String(), d.Hash()) || !strings.Contains(out.String(), "write-worktree") {
			t.Fatal("approval omitted definition/capabilities")
		}
		invoke(t, c, "pause", "news")
		if !jobsTestRows(t, c.actions)[0].Paused {
			t.Fatal("pause not saved")
		}
		invoke(t, c, "resume", "news")
		if jobsTestRows(t, c.actions)[0].Paused {
			t.Fatal("resume not saved")
		}
		invoke(t, c, "run", "news")
		runs, err := c.actions.History(d.ID())
		jobsTestOK(t, err)
		if len(runs) != 1 || runs[0].Slot != "manual" {
			t.Fatalf("runs: %+v", runs)
		}
		id := runs[0].ID
		_, err = r.Finish(id, "token", jobs.Result{Token: "token", Status: jobs.Succeeded, Summary: "finished\x1b[31m\nforged", Artifacts: []string{"report.md\x1b]0;title\a"}})
		jobsTestOK(t, err)
		out.Reset()
		invoke(t, c, "log", "news")
		invoke(t, c, "show", id)
		for _, want := range []string{id, "succeeded", "Summary: finished\\u001b", "Artifact: report.md\\u001b", "Output log:", "Started:", "Ended:"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("history/show missing %q: %s", want, out)
			}
		}
		if strings.ContainsAny(out.String(), "\x1b\a") || strings.Contains(out.String(), "\nforged") {
			t.Fatal("unsafe result output")
		}
		invoke(t, c, "run", "news")
		runs, err = c.actions.History(d.ID())
		jobsTestOK(t, err)
		id = runs[0].ID
		r.Leftover = []jobs.Process{{PID: 123, Command: "evil\x1b[2J\rcommand"}}
		out.Reset()
		invoke(t, c, "stop", id)
		if !strings.Contains(out.String(), "stopped (unverified)") || !strings.Contains(out.String(), "evil\\u001b") {
			t.Fatalf("stop: %s", out)
		}
		if err := c.run([]string{"run", "news"}); err == nil {
			t.Fatal("unverified stop released lock")
		}
		invoke(t, c, "accept", id)
		runs, err = c.actions.History(d.ID())
		jobsTestOK(t, err)
		if !runs[0].Accepted || runs[0].HoldsLock() {
			t.Fatal("accept failed to release")
		}
		invoke(t, c, "run", "news")
		before, err := os.ReadFile(jobsYAMLPath(c.repo))
		jobsTestOK(t, err)
		c.in = strings.NewReader("no\n")
		if err := c.run([]string{"rm", "news"}); err == nil {
			t.Fatal("removed without confirmation")
		}
		after, err := os.ReadFile(jobsYAMLPath(c.repo))
		jobsTestOK(t, err)
		if !bytes.Equal(before, after) {
			t.Fatal("declined rm wrote file")
		}
		c.in = strings.NewReader("remove " + d.ID() + "\n")
		out.Reset()
		invoke(t, c, "rm", "news")
		if len(jobsTestRows(t, c.actions)) != 0 || !strings.Contains(out.String(), "-    news:") {
			t.Fatalf("remove failed: %s", out)
		}
	})
	t.Run("full requires exact hash confirmation", func(t *testing.T) {
		c, _, out := setup(t)
		j := jobsTestJob("full")
		j.Capabilities = []jobs.Capability{jobs.CapFull}
		jobsTestOK(t, c.actions.Save(c.repo, j, jobsTestCoord()))
		d := jobsTestRows(t, c.actions)[0].Def
		for _, answer := range []string{"", "yes\n", "approve full wrong\n"} {
			c.in = strings.NewReader(answer)
			if err := c.run([]string{"approve", "full"}); err == nil {
				t.Fatal("full approved without typed hash")
			}
			if jobsTestRows(t, c.actions)[0].Approved {
				t.Fatal("declined approval persisted")
			}
		}
		if !strings.Contains(out.String(), d.Hash()) || !strings.Contains(out.String(), "full") {
			t.Fatal("missing approval disclosure")
		}
		c.in = strings.NewReader("approve full " + d.Hash() + "\n")
		invoke(t, c, "approve", "full")
		if !jobsTestRows(t, c.actions)[0].Approved {
			t.Fatal("approval not saved")
		}
	})
	t.Run("done valid result and malformed input", func(t *testing.T) {
		c, _, _ := setup(t)
		dir := t.TempDir()
		c.getenv = func(key string) string {
			if key == "PTLN_JOB_TOKEN" {
				return "secret-token"
			}
			return dir
		}
		invoke(t, c, "done", "--status", "succeeded", "--summary", "all done")
		res, err := jobs.ReadResult(jobs.Run{ResultDir: dir}, "secret-token")
		jobsTestOK(t, err)
		if res.Summary != "all done" {
			t.Fatal(res)
		}
		before, err := os.ReadFile(filepath.Join(dir, "result.json"))
		jobsTestOK(t, err)
		for _, args := range [][]string{{"done"}, {"done", "--status", "running", "--summary", "bad"}, {"done", "--status", "failed"}, {"done", "--status", "failed", "--summary", strings.Repeat("x", 2001)}, {"done", "--status", "failed", "--summary", "bad", "extra"}, {"done", "--wat"}, {"wat"}, {"run"}, {"show", "missing"}, {"approve", "missing"}, {"rm", "missing"}, {"pause", "missing"}, {"add", "extra"}, {"tab", "extra"}} {
			if err := c.run(args); err == nil {
				t.Fatalf("accepted %q", args)
			}
		}
		after, err := os.ReadFile(filepath.Join(dir, "result.json"))
		jobsTestOK(t, err)
		if !bytes.Equal(before, after) {
			t.Fatal("invalid done changed result")
		}
		invoke(t, c, "done", "--status", "failed", "--summary", "failed intentionally")
		c.getenv = func(string) string { return "" }
		if err := c.run([]string{"done", "--status", "succeeded", "--summary", "ok"}); err == nil {
			t.Fatal("missing environment allowed")
		}
	})
	t.Run("invalid add and duplicate write nothing", func(t *testing.T) {
		for _, input := range []string{"", "bad\nprompt.md\nwrong cron\ncodex\nread-repo\nlocal-only\nUTC\n", "bad\nmissing.md\ndaily\ncodex\nread-repo\nlocal-only\nUTC\n", "bad\nprompt.md\ndaily\ncodex\nread-repo\ncoordinated\nUTC\n", "bad\nprompt.md\ndaily\ncodex\nread-repo\nlocal-only\ninvalid-zone\n"} {
			c, _, _ := setup(t)
			c.in = strings.NewReader(input)
			if err := c.run([]string{"add"}); err == nil {
				t.Fatalf("accepted %q", input)
			}
			if _, err := os.Stat(jobsYAMLPath(c.repo)); !os.IsNotExist(err) {
				t.Fatal("invalid add wrote YAML")
			}
		}
		c, _, _ := setup(t)
		jobsTestOK(t, c.actions.Save(c.repo, jobsTestJob("news"), jobsTestCoord()))
		before, err := os.ReadFile(jobsYAMLPath(c.repo))
		jobsTestOK(t, err)
		c.in = strings.NewReader("news\n")
		if err := c.run([]string{"add"}); err == nil {
			t.Fatal("overwrote existing name")
		}
		after, err := os.ReadFile(jobsYAMLPath(c.repo))
		jobsTestOK(t, err)
		if !bytes.Equal(before, after) {
			t.Fatal("duplicate wrote YAML")
		}
	})
	t.Run("schedule presets and event definitions", func(t *testing.T) {
		for _, tc := range []struct{ input, schedule, event string }{
			{"hourly", "0 * * * *", ""},
			{"daily", "0 7 * * *", ""},
			{"weekly", "0 7 * * 1", ""},
			{"15 9 * * 1-5", "15 9 * * 1-5", ""},
			{"event:loop.accepted", "", "loop.accepted"},
		} {
			c, _, _ := setup(t)
			// Final answer deliberately has no newline, as with redirected form input.
			c.in = strings.NewReader("preset\nprompt.md\n" + tc.input + "\nclaude\nfull\nlocal-only\nAmerica/Vancouver")
			invoke(t, c, "add")
			row := jobsTestRows(t, c.actions)[0]
			if row.Def.Job.On.Schedule != tc.schedule || row.Def.Job.On.Event != tc.event || row.Def.Coordination.TZ != "America/Vancouver" || row.Def.Job.Engine != "claude" || !row.Def.Has(jobs.CapFull) {
				t.Fatalf("wrong saved form: %+v", row.Def)
			}
		}
	})
	t.Run("help covers every command", func(t *testing.T) {
		spec, ok := clispec.Lookup("jobs")
		if !ok {
			t.Fatal("no registry spec")
		}
		var out bytes.Buffer
		clispec.PrintHelp(&out, spec)
		for _, cmd := range []string{"add", "approve", "run", "stop", "accept", "pause|resume", "rm", "log", "show", "done", "tab"} {
			if !strings.Contains(out.String(), "ptln jobs "+cmd) {
				t.Fatalf("help omits %s", cmd)
			}
		}
	})
	t.Run("untrusted text and ambiguity", func(t *testing.T) {
		c, r, out := setup(t)
		jobsTestOK(t, c.actions.Save(c.repo, jobsTestJob("news"), jobsTestCoord()))
		repo2 := jobsTestRepo(t)
		jobsTestOK(t, c.actions.Save(repo2, jobsTestJob("news"), jobsTestCoord()))
		if err := c.run([]string{"approve", "news"}); err == nil || !strings.Contains(err.Error(), "ambiguous") {
			t.Fatal("ambiguous name selected")
		}
		rows := jobsTestRows(t, c.actions)
		d := rows[0].Def
		invoke(t, c, "approve", d.ID())
		run, err := r.Start(context.Background(), d, jobs.StartOptions{})
		jobsTestOK(t, err)
		run.LogPath = "/tmp/evil\x1b]52;c;secret\a"
		run.Reason = "reason\u202e"
		jobsTestOK(t, r.store.Save(run))
		// Exercise the durable history path, including unsafe stored summaries.
		run.Result = &jobs.Result{Summary: "summary\x1b[2J\nforged"}
		jobsTestOK(t, r.store.Save(run))
		out.Reset()
		invoke(t, c)
		if strings.ContainsAny(out.String(), "\x1b\a\u202e") || strings.Contains(out.String(), "\nforged") {
			t.Fatal("unsafe list output")
		}
		out.Reset()
		c.show(run)
		if strings.ContainsAny(out.String(), "\x1b\a\u202e") {
			t.Fatal("unsafe show output")
		}
		if got := jobsText("name\x00\x7f\u009b\u202e\u2028"); strings.ContainsAny(got, "\x00\x7f\u009b\u202e\u2028") {
			t.Fatal("unsafe unicode controls")
		}
	})
}
