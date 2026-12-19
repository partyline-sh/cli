package main

import (
	"bytes"
	"context"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/jobs"
)

// A jobs.yaml that arrived through git (no `ptln jobs add`) is registered by any jobs command run
// inside its repository; nothing becomes approved; non-repositories, the home directory and
// partyline's own state are never registered.
func TestJobsFollowupsRegisterOnUse(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home, err := filepath.EvalSymlinks(t.TempDir())
	jobsTestOK(t, err)
	repo := jobsTestRepo(t)
	jobsTestOK(t, os.MkdirAll(filepath.Join(repo, ".partyline"), 0o700))
	jobsTestWrite(t, filepath.Join(repo, ".partyline", "jobs.yaml"), "coordination:\n  mode: local-only\n  tz: America/Edmonton\njobs:\n  news:\n    engine: codex\n    prompt: prompt.md\n    capabilities: [write-worktree]\n    on: { schedule: \"0 7 * * *\" }\n")
	a := newJobsActions(home, jobs.Store{Root: filepath.Join(home, ".partyline", "jobs", "runs")}, nil)

	var out bytes.Buffer
	c := jobsCLI{actions: a, repo: filepath.Join(repo), in: strings.NewReader(""), out: &out, getenv: func(string) string { return "" }}
	jobsRegisterHere(a, repo, io.Discard)
	jobsTestOK(t, c.run(nil))
	if !strings.Contains(out.String(), "#news") {
		t.Fatalf("a jobs.yaml from git was not listed after a jobs command in its repo:\n%s", out.String())
	}
	for _, row := range jobsTestRows(t, a) {
		if row.Approved {
			t.Errorf("registration approved %s", row.Def.ID())
		}
	}

	reg := a.(interface{ RegisterRepo(string) (bool, error) })
	if added, _ := reg.RegisterRepo(repo); added {
		t.Error("registering the same repo twice added it again")
	}
	if added, _ := reg.RegisterRepo(t.TempDir()); added {
		t.Error("a directory that is not a repository was registered")
	}
	// The home directory itself, even as a repository with a jobs.yaml, is never registered.
	jobsFollowupGit(t, "init", "-q", home)
	jobsTestOK(t, os.MkdirAll(filepath.Join(home, ".partyline"), 0o700))
	jobsTestWrite(t, filepath.Join(home, ".partyline", "jobs.yaml"), "coordination: {mode: local-only, tz: UTC}\njobs: {}\n")
	if added, _ := reg.RegisterRepo(home); added {
		t.Error("the home directory was registered")
	}
	// Nor a run worktree under partyline's state, which carries the repo's jobs.yaml.
	wt := filepath.Join(home, ".partyline", "jobs", "worktrees", "run-1")
	jobsTestOK(t, os.MkdirAll(filepath.Join(wt, ".partyline"), 0o700))
	jobsFollowupGit(t, "init", "-q", wt)
	jobsTestWrite(t, filepath.Join(wt, ".partyline", "jobs.yaml"), "coordination: {mode: local-only, tz: UTC}\njobs: {}\n")
	if added, _ := reg.RegisterRepo(wt); added {
		t.Error("a run worktree under partyline state was registered")
	}
}

// Inside a run, `ptln` resolves to the runner's own build (the supervisor executable), so the
// agent's `ptln jobs done` can't hit an older installed ptln without the jobs command.
func TestJobsFollowupsRunUsesOwnPtln(t *testing.T) {
	// The engine calls `ptln jobs done` through PATH, exactly as an agent does; the result it writes
	// carries the resolved ptln path, so the test proves both that the call works and which binary ran.
	f := newJobsRunnerFixture(t, `p=$(command -v ptln)
ptln jobs done --status succeeded --summary "$(readlink "$p")"
`)
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	run = jobsRunnerWait(t, f.r, run.ID)
	if run.State != jobs.Succeeded || run.Result == nil {
		t.Fatalf("ptln jobs done inside the run did not produce a valid result: %+v", run)
	}
	want, _ := filepath.EvalSymlinks(f.r.supervisorExecutable)
	got, _ := filepath.EvalSymlinks(run.Result.Summary)
	if got == "" || got != want {
		t.Fatalf("ptln inside the run is %q, want the supervisor executable %q", run.Result.Summary, want)
	}
}

// The Jobs docs describe the tab that exists, not one that is "coming".
func TestJobsFollowupsDocs(t *testing.T) {
	needWeb(t)
	b, err := os.ReadFile(filepath.Join("web", "src", "app", "(marketing)", "docs", "jobs", "page.mdx"))
	jobsTestOK(t, err)
	page := string(b)
	if strings.Contains(page, "availability message") || strings.Contains(page, "comes in the next step") {
		t.Error("the Jobs docs still describe the tab as unavailable")
	}
	for _, key := range []string{"`n` new", "`a` approve", "`s` stop", "`A` accept", "registers that repository"} {
		if !strings.Contains(page, key) {
			t.Errorf("the Jobs docs page does not mention %q", key)
		}
	}
}

func jobsFollowupGit(t *testing.T, args ...string) {
	t.Helper()
	if out, err := osexec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}
