package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"partyline.sh/partyline/internal/jobs"
)

// Regressions for Codex's full-feature review of the jobs runner, form and CLI.

// A valid "succeeded" result file never hides a failed engine process.
func TestJobsReviewFixesNonzeroExit(t *testing.T) {
	f := newJobsRunnerFixture(t, jobsRunnerSuccess+"\nexit 23\n")
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	started, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	got := jobsRunnerWait(t, f.r, started.ID)
	if got.State != jobs.Failed || !strings.Contains(got.Reason, "engine exited 23") {
		t.Fatalf("non-zero engine exit with a success file: state %s, reason %q", got.State, got.Reason)
	}
	if got.Result == nil {
		t.Error("the result file should be kept for inspection")
	}
}

// A supervisor.json whose PID now belongs to an unrelated live process is not trusted: the run is
// unknown, and Stop does not signal that process.
func TestJobsReviewFixesReusedPID(t *testing.T) {
	f := newJobsRunnerFixture(t, jobsRunnerSuccess)
	peer := exec.Command("/bin/sleep", "60")
	jobsTestOK(t, peer.Start())
	defer func() { _ = peer.Process.Kill(); _ = peer.Wait() }()
	run := jobs.Run{ID: "stale-supervisor", JobID: f.d.ID(), State: jobs.Running, Started: time.Now().Add(-time.Hour)}
	jobsTestOK(t, f.r.store.Prepare(&run))
	jobsTestOK(t, f.r.store.Save(run))
	jobsTestOK(t, writeJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "supervisor.json"), jobsSupervisor{PID: peer.Process.Pid}))
	got, err := f.r.Get(run.ID)
	jobsTestOK(t, err)
	if got.State != jobs.Unknown {
		t.Fatalf("an unrelated live PID was treated as this run's supervisor: %s", got.State)
	}
	// Stop on a run that is still recorded running must not signal the unrelated process.
	run2 := jobs.Run{ID: "stale-supervisor-2", JobID: f.d.ID(), State: jobs.Running, Started: time.Now().Add(-time.Hour)}
	jobsTestOK(t, f.r.store.Prepare(&run2))
	jobsTestOK(t, f.r.store.Save(run2))
	jobsTestOK(t, writeJobsJSON(filepath.Join(f.r.store.Dir(run2.JobID, run2.ID), "supervisor.json"), jobsSupervisor{PID: peer.Process.Pid}))
	_, _ = f.r.Stop(context.Background(), run2.ID)
	time.Sleep(100 * time.Millisecond)
	if err := unix.Kill(peer.Process.Pid, 0); err != nil {
		t.Fatalf("Stop signalled an unrelated process that reused the supervisor PID: %v", err)
	}
}

// A background child left by a finished run does not keep the job locked.
func TestJobsReviewFixesBackgroundChildLock(t *testing.T) {
	f := newJobsRunnerFixture(t, `cat >/dev/null
/bin/sleep 60 >/dev/null 2>&1 &
printf '%s' "$!" > "$PTLN_JOB_RESULT_DIR/child.pid"
printf '{"token":"%s","status":"succeeded","summary":"done"}' "$PTLN_JOB_TOKEN" > "$PTLN_JOB_RESULT_DIR/result.json"
`)
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	first, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	first = jobsRunnerWait(t, f.r, first.ID)
	b := jobsStopWaitFile(t, filepath.Join(first.ResultDir, "child.pid"))
	var child int
	if _, err := fmt.Sscan(string(b), &child); err != nil {
		t.Fatal(err)
	}
	defer unix.Kill(child, unix.SIGKILL)
	if first.State != jobs.Succeeded {
		t.Fatalf("first run: %+v", first)
	}
	var meta jobsSupervisor
	jobsTestOK(t, readJobsJSON(filepath.Join(f.r.store.Dir(first.JobID, first.ID), "supervisor.json"), &meta))
	for until := time.Now().Add(3 * time.Second); unix.Kill(meta.PID, 0) == nil && time.Now().Before(until); {
		time.Sleep(10 * time.Millisecond)
	}
	jobsTestWrite(t, filepath.Join(f.home, "engine.sh"), jobsRunnerSuccess)
	second, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	if err != nil {
		t.Fatalf("a finished run's background child kept the job locked: %v", err)
	}
	_ = jobsRunnerWait(t, f.r, second.ID)
}

// The form's and `ptln jobs add`'s defaults create a job the runner accepts; an unsupported pick is
// refused before anything is saved.
func TestJobsReviewFixesDefaultsRun(t *testing.T) {
	jobsTestSandboxAvailable(t)
	t.Chdir(jobsTestRepo(t))
	m := newJobsTabModel(nil)
	opened := m.openForm(false)().(jobsTabFormOpened)
	jobsTestOK(t, opened.err)
	form := opened.form
	form.values[1], form.values[2] = "news", "prompt.md"
	j, c, err := form.definition()
	jobsTestOK(t, err)
	if err := jobsEngineSupported(jobs.Definition{Coordination: c, Job: j}); err != nil {
		t.Fatalf("the default new-job form creates an unrunnable job: %v", err)
	}
	form.values[5] = "read-repo"
	if err := form.supported(); err == nil {
		t.Error("an unsupported codex profile was accepted by the form")
	}
	form.values[4], form.values[5] = "claude", "write-worktree"
	if err := form.supported(); err == nil {
		t.Error("an unsupported claude profile was accepted by the form")
	}
}

// Choosing an event trigger says, in the form, that events are not dispatched yet.
func TestJobsReviewFixesEventNote(t *testing.T) {
	m := newJobsTabModel(nil)
	m.loading = false
	m.modal = "form"
	m = m.sized(120, 38)
	m.form = jobsTabForm{values: [12]string{"/workspace/repo", "rec", "prompt.md", "event:loop.accepted", "codex", "write-worktree", "local-only", "UTC"}}
	if got := ansix.Strip(m.View().Content); !strings.Contains(got, "not dispatched yet") {
		t.Fatalf("event trigger without the not-dispatched note:\n%s", got)
	}
	m.form.values[3] = "daily 07:00"
	if got := ansix.Strip(m.View().Content); strings.Contains(got, "not dispatched yet") {
		t.Error("the event note shows for a scheduled job")
	}
}

// `ptln jobs tab` registers the current repository before opening the UI, and a registration
// error is reported in one line without stopping the command.
func TestJobsReviewFixesTabRegisters(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home, err := filepath.EvalSymlinks(t.TempDir())
	jobsTestOK(t, err)
	t.Setenv("HOME", home)
	repo := jobsTestRepo(t)
	jobsTestOK(t, os.MkdirAll(filepath.Join(repo, ".partyline"), 0o700))
	jobsTestWrite(t, filepath.Join(repo, ".partyline", "jobs.yaml"), "coordination: {mode: local-only, tz: UTC}\njobs: {}\n")
	t.Chdir(repo)
	old := jobsTabEntry
	t.Cleanup(func() { jobsTabEntry = old })
	opened := false
	jobsTabEntry = func() { opened = true }
	jobsMain([]string{"tab"})
	if !opened {
		t.Fatal("the tab entry was not reached")
	}
	var repos []string
	jobsTestOK(t, readJobsJSON(filepath.Join(home, ".partyline", "jobs", "repos.json"), &repos))
	if len(repos) != 1 || repos[0] != repo {
		t.Fatalf("ptln jobs tab did not register the repo: %v", repos)
	}
	var errw bytes.Buffer
	jobsRegisterHere(failingRegister{}, repo, &errw)
	if lines := strings.Count(strings.TrimSpace(errw.String()), "\n"); errw.Len() == 0 || lines != 0 {
		t.Errorf("a registration error should be one reported line, got %q", errw.String())
	}
}

type failingRegister struct{ jobsActions }

func (failingRegister) RegisterRepo(string) (bool, error) {
	return false, fmt.Errorf("registry locked")
}

// Overlapping liveness probes of a dead supervisor both see it gone: a probe never takes a lock
// another probe can mistake for the supervisor's. A live supervisor's exclusive lock still reads alive.
func TestJobsReviewP2ProbesDoNotBlockEachOther(t *testing.T) {
	dir := t.TempDir()
	lockPath := jobsSupervisorLock(dir)
	jobsTestWrite(t, lockPath, "")
	other, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	jobsTestOK(t, err)
	defer other.Close()
	jobsTestOK(t, unix.Flock(int(other.Fd()), unix.LOCK_SH|unix.LOCK_NB)) // a concurrent probe
	meta := jobsSupervisor{PID: os.Getpid()}
	if jobsSupervisorAlive(dir, meta) {
		t.Fatal("a concurrent probe made a dead supervisor look alive")
	}
	jobsTestOK(t, unix.Flock(int(other.Fd()), unix.LOCK_UN))
	jobsTestOK(t, unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB)) // the supervisor itself
	if !jobsSupervisorAlive(dir, meta) {
		t.Fatal("a live supervisor's lock read as gone")
	}
}

// Through the form's real Enter path: an unsupported pick is refused with the matrix reason and
// jobs.yaml is unchanged.
func TestJobsReviewP2FormEnterRefusesUnsupported(t *testing.T) {
	m, _, _ := jobsTabFixture(t)
	path := jobsYAMLPath(m.rows[0].Repo)
	before, err := os.ReadFile(path)
	jobsTestOK(t, err)
	m = jobsTabPress(t, m, "n")
	m = jobsTabSetField(t, m, 1, "rec")
	m = jobsTabSetField(t, m, 2, "prompt.md")
	m = jobsTabSetField(t, m, 4, "claude") // default caps write-worktree: claude can't enforce it
	m = jobsTabPress(t, m, "enter")
	if m.modal != "form" || m.err == nil || !strings.Contains(m.err.Error(), "claude requires full") {
		t.Fatalf("unsupported pick through Enter: modal %s, err %v", m.modal, m.err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatal("an unsupported job was written")
	}
}

// `ptln jobs add` with every default saves a job the runner accepts; claude with the default
// capabilities is refused and nothing is written.
func TestJobsReviewP2AddDefaults(t *testing.T) {
	jobsTestSandboxAvailable(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home, repo := t.TempDir(), jobsTestRepo(t)
	a := newJobsActions(home, jobs.Store{Root: filepath.Join(home, "runs")}, nil)
	run := func(input string) (string, error) {
		var out bytes.Buffer
		c := jobsCLI{actions: a, repo: repo, in: strings.NewReader(input), out: &out, getenv: func(string) string { return "" }}
		err := c.run([]string{"add"})
		return out.String(), err
	}
	if _, err := run("news\nprompt.md\n\n\n\n\n\n"); err != nil {
		t.Fatalf("add with defaults: %v", err)
	}
	rows := jobsTestRows(t, a)
	if len(rows) != 1 {
		t.Fatalf("rows %d", len(rows))
	}
	if err := jobsEngineSupported(rows[0].Def); err != nil {
		t.Fatalf("add's defaults saved an unrunnable job: %v", err)
	}
	before, _ := os.ReadFile(jobsYAMLPath(repo))
	if _, err := run("rec\nprompt.md\n\nclaude\n\n\n\n"); err == nil || !strings.Contains(err.Error(), "claude requires full") {
		t.Fatalf("claude with default caps was not refused: %v", err)
	}
	after, _ := os.ReadFile(jobsYAMLPath(repo))
	if string(after) != string(before) {
		t.Fatal("a refused add wrote jobs.yaml")
	}
}

// A failed engine with no result still records its own exit in the reason.
func TestJobsReviewP2ExitReasonWithoutResult(t *testing.T) {
	f := newJobsRunnerFixture(t, "cat >/dev/null\nexit 7\n")
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	started, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	got := jobsRunnerWait(t, f.r, started.ID)
	if got.State != jobs.Failed || !strings.Contains(got.Reason, "engine exited 7") {
		t.Fatalf("state %s, reason %q", got.State, got.Reason)
	}
}

// When registration fails inside jobsMain, the command still runs (the tab opens) and one line is
// written to stderr.
func TestJobsReviewP2MainRegistrationFailure(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home, err := filepath.EvalSymlinks(t.TempDir())
	jobsTestOK(t, err)
	t.Setenv("HOME", home)
	repo := jobsTestRepo(t)
	jobsTestOK(t, os.MkdirAll(filepath.Join(repo, ".partyline"), 0o700))
	jobsTestWrite(t, filepath.Join(repo, ".partyline", "jobs.yaml"), "coordination: {mode: local-only, tz: UTC}\njobs: {}\n")
	jobsTestOK(t, os.MkdirAll(filepath.Join(home, ".partyline", "jobs", "repos.json"), 0o700)) // unreadable as JSON
	t.Chdir(repo)
	old := jobsTabEntry
	t.Cleanup(func() { jobsTabEntry = old })
	opened := false
	jobsTabEntry = func() { opened = true }
	r, w, err := os.Pipe()
	jobsTestOK(t, err)
	stderr := os.Stderr
	os.Stderr = w
	jobsMain([]string{"tab"})
	os.Stderr = stderr
	w.Close()
	b, _ := io.ReadAll(r)
	if !opened {
		t.Fatal("a registration failure stopped the tab from opening")
	}
	if got := strings.TrimSpace(string(b)); got == "" || strings.Count(got, "\n") != 0 || !strings.Contains(got, "could not register") {
		t.Fatalf("want one stderr line about registration, got %q", got)
	}
}
