package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

// TestJobsRunnerStarter is re-executed as a short-lived caller. The supervisor
// must finish after this process exits, with no goroutine in the test owning it.
func TestJobsRunnerStarter(t *testing.T) {
	if os.Getenv("PTLN_TEST_JOB_STARTER") != "1" {
		return
	}
	home := os.Getenv("PTLN_TEST_JOB_HOME")
	var def jobs.Definition
	jobsTestOK(t, readJobsJSON(filepath.Join(home, "definition.json"), &def))
	r := newLocalJobsRunner(home, jobs.Store{Root: filepath.Join(home, "runs")})
	r.supervisorExecutable = os.Args[0]
	r.engineCommand = func(jobs.Definition) (*exec.Cmd, error) {
		return exec.Command("/bin/sh", filepath.Join(home, "engine.sh")), nil
	}
	run, err := r.Start(context.Background(), def, jobs.StartOptions{})
	jobsTestOK(t, err)
	jobsTestOK(t, writeJobsJSON(filepath.Join(home, "started.json"), run))
}

type jobsRunnerFixture struct {
	r          *localJobsRunner
	d          jobs.Definition
	repo, home string
}

func newJobsRunnerFixture(t *testing.T, script string) jobsRunnerFixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	jobsTestHermeticSecrets(t)
	home, repo := t.TempDir(), jobsTestRepo(t)
	for _, args := range [][]string{{"-C", repo, "add", "."}, {"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "fixture"}} {
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	r := newLocalJobsRunner(home, jobs.Store{Root: filepath.Join(home, "runs")})
	r.supervisorExecutable = os.Args[0]
	scriptPath := filepath.Join(home, "engine.sh")
	jobsTestWrite(t, scriptPath, script)
	r.engineCommand = func(jobs.Definition) (*exec.Cmd, error) { return exec.Command("/bin/sh", scriptPath), nil }
	d, err := jobs.NewDefinition("local:"+repo, jobs.File{Coordination: jobsTestCoord(), Jobs: map[string]jobs.Job{"news": jobsTestJob("news")}}, "news", []byte("first prompt"))
	jobsTestOK(t, err)
	jobsTestOK(t, r.approvals.Approve(d))
	f := jobsRunnerFixture{r: r, d: d, repo: repo, home: home}
	t.Cleanup(func() {
		runs, _ := r.rawList("")
		for _, run := range runs {
			var meta jobsSupervisor
			_ = readJobsJSON(filepath.Join(r.store.Dir(run.JobID, run.ID), "supervisor.json"), &meta)
			if jobsAlive(meta.PID) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				_, _ = r.Stop(ctx, run.ID)
				cancel()
				_ = unix.Kill(meta.PID, unix.SIGTERM)
				until := time.Now().Add(time.Second)
				for jobsAlive(meta.PID) && time.Now().Before(until) {
					time.Sleep(10 * time.Millisecond)
				}
			}
		}
	})
	return f
}
func jobsRunnerWait(t *testing.T, r *localJobsRunner, id string) jobs.Run {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		run, err := r.Get(id)
		jobsTestOK(t, err)
		if run.State.Terminal() {
			return run
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("run did not finish")
	return jobs.Run{}
}

const jobsRunnerSuccess = `cat > received-prompt
printf 'engine output\n'
printf 'engine stderr\n' >&2
printf artifact > report.txt
printf '{"token":"%s","status":"succeeded","summary":"done","artifacts":["report.txt"]}' "$PTLN_JOB_TOKEN" > "$PTLN_JOB_RESULT_DIR/result.json"
`

func TestJobsRunner(t *testing.T) {
	t.Run("success artifacts and immutable approved prompt", func(t *testing.T) {
		f := newJobsRunnerFixture(t, "sleep 0.2\n"+strings.Replace(jobsRunnerSuccess, `["report.txt"]`, `["report.txt","received-prompt"]`, 1))
		// Approve uncommitted bytes, proving the HEAD worktree prompt is not used.
		approved := []byte("approved bytes\nwith exact whitespace \n")
		jobsTestWrite(t, filepath.Join(f.repo, "prompt.md"), string(approved))
		f.d.PromptSHA256 = fmt.Sprintf("%x", sha256ForJobsTest(approved))
		jobsTestOK(t, f.r.approvals.Approve(f.d))
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		jobsTestWrite(t, filepath.Join(f.repo, "prompt.md"), "edited after start")
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Succeeded || run.Result == nil {
			t.Fatalf("%+v", run)
		}
		b, err := os.ReadFile(run.Result.Artifacts[0])
		jobsTestOK(t, err)
		if string(b) != "artifact" {
			t.Fatal(string(b))
		}
		worktree := filepath.Join(f.r.base(), "worktrees", run.ID)
		// State is saved before cleanup, so wait until supervisor exits/removes worktree.
		for until := time.Now().Add(time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
			if _, e := os.Stat(worktree); errors.Is(e, os.ErrNotExist) {
				break
			}
		}
		if _, err := os.Stat(worktree); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("worktree retained: %v", err)
		}
		received, err := os.ReadFile(run.Result.Artifacts[1])
		jobsTestOK(t, err)
		if !strings.HasSuffix(string(received), "\n\n"+string(approved)) {
			t.Fatalf("engine prompt: %q", received)
		}
		snapshot, err := os.ReadFile(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "prompt.md"))
		jobsTestOK(t, err)
		if string(snapshot) != string(approved) {
			t.Fatalf("snapshot %q", snapshot)
		}
		log, err := os.ReadFile(run.LogPath)
		jobsTestOK(t, err)
		if !strings.Contains(string(log), "engine output") || !strings.Contains(string(log), "engine stderr") {
			t.Fatal(string(log))
		}
		current, err := os.ReadFile(filepath.Join(f.repo, "prompt.md"))
		jobsTestOK(t, err)
		if string(current) != "edited after start" {
			t.Fatal("checkout changed")
		}
	})
	t.Run("engine receives snapshot", func(t *testing.T) {
		f := newJobsRunnerFixture(t, strings.Replace(jobsRunnerSuccess, `["report.txt"]`, `["received-prompt"]`, 1))
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		jobsTestWrite(t, filepath.Join(f.repo, "prompt.md"), "new prompt")
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Succeeded {
			t.Fatalf("%+v", run)
		}
		b, err := os.ReadFile(run.Result.Artifacts[0])
		jobsTestOK(t, err)
		if !strings.HasSuffix(string(b), "\n\nfirst prompt") || strings.Contains(string(b), "new prompt") {
			t.Fatalf("prompt: %q", b)
		}
	})
	for _, tc := range []struct {
		name, script string
		state        jobs.State
	}{
		{"no result", "cat >/dev/null\nexit 0\n", jobs.Failed},
		{"wrong token", `cat >/dev/null
printf '{"token":"wrong","status":"succeeded","summary":"bad"}' > "$PTLN_JOB_RESULT_DIR/result.json"
`, jobs.Failed},
		{"timeout", "cat >/dev/null\nsleep 20\n", jobs.TimedOut},
		{"escaping artifact", strings.Replace(jobsRunnerSuccess, `["report.txt"]`, `["../escape"]`, 1), jobs.Failed},
		{"symlink escaping artifact", "ln -s /etc/passwd report.txt\n" + strings.Replace(jobsRunnerSuccess, "printf artifact > report.txt", "", 1), jobs.Failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newJobsRunnerFixture(t, tc.script)
			if tc.state == jobs.TimedOut {
				// Long enough for `git worktree add` on a slow disk (the release runner's work dir is on
				// an HDD), so the deadline lands while the engine runs and the failed worktree exists;
				// the engine sleeps 20 s, so it still times out.
				f.r.runLimit = 3 * time.Second
			}
			run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
			jobsTestOK(t, err)
			run = jobsRunnerWait(t, f.r, run.ID)
			if run.State != tc.state {
				t.Fatalf("%+v", run)
			}
			if (tc.name == "no result" || tc.name == "wrong token") && run.Reason != "no result" {
				t.Fatalf("%+v", run)
			}
			if _, err := os.Stat(filepath.Join(f.r.base(), "worktrees", run.ID)); err != nil {
				t.Fatalf("failure worktree: %v", err)
			}
			if tc.state == jobs.TimedOut {
				var launch jobsLaunch
				jobsTestOK(t, readJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "launch.json"), &launch))
				jobsTestOK(t, writeJobsJSON(filepath.Join(run.ResultDir, "result.json"), jobs.Result{Token: launch.Token, Status: jobs.Succeeded, Summary: "late"}))
				run, err = f.r.Get(run.ID)
				jobsTestOK(t, err)
				// The late result is evidence only: the lock is still decided by whether the stop was verified.
				if run.Result == nil || run.State != jobs.TimedOut || run.HoldsLock() == run.StopVerified {
					t.Fatalf("%+v", run)
				}
			}
		})
	}
	t.Run("artifact size cap", func(t *testing.T) {
		// /dev/urandom is readable in the isolated check sandbox; /dev/zero is not.
		f := newJobsRunnerFixture(t, strings.Replace(jobsRunnerSuccess, "printf artifact > report.txt", "dd if=/dev/urandom of=report.txt bs=1048576 count=33 || exit 1", 1))
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Failed || !strings.Contains(run.Reason, "32 MiB") {
			log, err := os.ReadFile(run.LogPath)
			jobsTestOK(t, err)
			t.Fatalf("%+v\noutput.log:\n%s", run, log)
		}
		if _, err := os.Stat(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "artifacts")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial artifacts: %v", err)
		}
	})
	t.Run("explicit failed result", func(t *testing.T) {
		f := newJobsRunnerFixture(t, strings.Replace(jobsRunnerSuccess, "succeeded", "failed", 1))
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Failed || run.Result == nil || run.Result.Summary != "done" || run.HoldsLock() {
			t.Fatalf("%+v", run)
		}
	})
	t.Run("supervisor death recovery", func(t *testing.T) {
		f := newJobsRunnerFixture(t, "cat >/dev/null\nsleep 20\n")
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		var meta jobsSupervisor
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			jobsTestOK(t, readJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "supervisor.json"), &meta))
			if meta.EnginePID > 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if meta.EnginePID == 0 {
			t.Fatal("engine never started")
		}
		defer unix.Kill(-meta.EnginePGID, unix.SIGKILL)
		jobsTestOK(t, unix.Kill(meta.PID, unix.SIGKILL))
		other := newLocalJobsRunner(f.home, f.r.store)
		run = jobsRunnerWait(t, other, run.ID)
		if run.State != jobs.Unknown || !run.HoldsLock() {
			t.Fatalf("%+v", run)
		}
		var launch jobsLaunch
		jobsTestOK(t, readJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "launch.json"), &launch))
		jobsTestOK(t, writeJobsJSON(filepath.Join(run.ResultDir, "result.json"), jobs.Result{Token: launch.Token, Status: jobs.Succeeded, Summary: "late"}))
		run, err = other.Get(run.ID)
		jobsTestOK(t, err)
		if run.Result == nil || run.State != jobs.Unknown || !run.HoldsLock() {
			t.Fatalf("%+v", run)
		}
	})
	t.Run("failure retention pruning", func(t *testing.T) {
		f := newJobsRunnerFixture(t, "cat >/dev/null\nexit 0\n")
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		run = jobsRunnerWait(t, f.r, run.ID)
		dir := filepath.Join(f.r.base(), "worktrees", run.ID)
		// Pruning keeps recent failures and removes expired trees on a later start.
		f.r.pruneWorktrees([]jobs.Run{run})
		if _, err := os.Stat(dir); err != nil {
			t.Fatal(err)
		}
		run.Ended = time.Now().Add(-8 * 24 * time.Hour)
		jobsTestOK(t, f.r.store.Save(run))
		next, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		jobsRunnerWait(t, f.r, next.ID)
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired worktree: %v", err)
		}
	})
	t.Run("unapproved and changed prompt refused", func(t *testing.T) {
		f := newJobsRunnerFixture(t, jobsRunnerSuccess)
		f.d.Job.Name = "other"
		if _, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{}); !errors.Is(err, jobs.ErrNotApproved) {
			t.Fatal(err)
		}
		f.d.Job.Name = "news"
		jobsTestWrite(t, filepath.Join(f.repo, "prompt.md"), "changed")
		if _, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{}); !errors.Is(err, jobs.ErrNotApproved) {
			t.Fatal(err)
		}
	})
	t.Run("second runner stop late result keeps lock", func(t *testing.T) {
		if _, err := jobsProcessTable(); err != nil {
			t.Skipf("host forbids process enumeration: %v", err)
		}
		// A child that left the run's process group survives the stop, so the stop is unverified.
		f := newJobsRunnerFixture(t, `cat >/dev/null
perl -MPOSIX -e 'POSIX::setsid() >= 0 or die $!; open F, ">", $ENV{PTLN_JOB_RESULT_DIR}."/child.pid" or die $!; print F "$$"; close F; sleep 600' &
sleep 20
`)
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		jobsDeadlineChild(t, run)
		other := newLocalJobsRunner(f.home, f.r.store)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		run, err = other.Stop(ctx, run.ID)
		jobsTestOK(t, err)
		if run.State != jobs.Stopped || !run.HoldsLock() {
			t.Fatalf("%+v", run)
		}
		var launch jobsLaunch
		jobsTestOK(t, readJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "launch.json"), &launch))
		jobsTestOK(t, writeJobsJSON(filepath.Join(run.ResultDir, "result.json"), jobs.Result{Token: launch.Token, Status: jobs.Succeeded, Summary: "late"}))
		run, err = other.Get(run.ID)
		jobsTestOK(t, err)
		if run.Result == nil || run.State != jobs.Stopped || !run.HoldsLock() {
			t.Fatalf("%+v", run)
		}
		if _, err = f.r.Start(context.Background(), f.d, jobs.StartOptions{}); !errors.Is(err, jobs.ErrBusy) {
			t.Fatal(err)
		}
		run, err = other.Accept(run.ID)
		jobsTestOK(t, err)
		if run.HoldsLock() {
			t.Fatal("accept did not release")
		}
	})
	t.Run("flock and store lock", func(t *testing.T) {
		f := newJobsRunnerFixture(t, "cat >/dev/null\nsleep 20\n")
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		if _, err = f.r.Start(context.Background(), f.d, jobs.StartOptions{}); !errors.Is(err, jobs.ErrBusy) {
			t.Fatal(err)
		}
		_, err = f.r.Accept(run.ID)
		if err == nil {
			t.Fatal("accepted active run")
		}
	})
	t.Run("starter exits supervisor continues", func(t *testing.T) {
		f := newJobsRunnerFixture(t, "sleep 0.5\n"+jobsRunnerSuccess)
		jobsTestOK(t, writeJobsJSON(filepath.Join(f.home, "definition.json"), f.d))
		child := exec.Command(os.Args[0], "-test.run=^TestJobsRunnerStarter$")
		child.Env = append(os.Environ(), "PTLN_TEST_JOB_STARTER=1", "PTLN_TEST_JOB_HOME="+f.home)
		out, err := child.CombinedOutput()
		if err != nil {
			t.Fatalf("starter: %v: %s", err, out)
		}
		var run jobs.Run
		jobsTestOK(t, readJobsJSON(filepath.Join(f.home, "started.json"), &run))
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Succeeded {
			t.Fatalf("%+v", run)
		}
	})
	t.Run("registered checkout and history recovery", func(t *testing.T) {
		f := newJobsRunnerFixture(t, jobsRunnerSuccess)
		out, err := exec.Command("git", "-C", f.repo, "config", "remote.origin.url", "https://github.com/example/repo.git").CombinedOutput()
		if err != nil {
			t.Fatalf("origin: %v: %s", err, out)
		}
		a := newJobsActions(f.home, f.r.store, f.r)
		jobsTestOK(t, a.Save(f.repo, f.d.Job, f.d.Coordination))
		f.d.RepoID = "github.com/example/repo"
		jobsTestOK(t, a.Approve(f.d))
		run, err := a.Runner().Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Succeeded {
			t.Fatalf("%+v", run)
		}
		orphan := jobs.Run{ID: "history-orphan", JobID: f.d.ID(), State: jobs.Running, Started: time.Now()}
		jobsTestOK(t, f.r.store.Prepare(&orphan))
		jobsTestOK(t, f.r.store.Save(orphan))
		fresh := newJobsActions(f.home, f.r.store, nil)
		history, err := fresh.History(f.d.ID())
		jobsTestOK(t, err)
		if len(history) != 2 || history[0].State != jobs.Unknown {
			t.Fatalf("%+v", history)
		}
	})
	t.Run("orphan recovery and stop without supervisor", func(t *testing.T) {
		f := newJobsRunnerFixture(t, jobsRunnerSuccess)
		run := jobs.Run{ID: "orphan", JobID: f.d.ID(), State: jobs.Running, Started: time.Now()}
		jobsTestOK(t, f.r.store.Prepare(&run))
		jobsTestOK(t, f.r.store.Save(run))
		other := newLocalJobsRunner(f.home, f.r.store)
		got, err := other.Get(run.ID)
		jobsTestOK(t, err)
		if got.State != jobs.Unknown || !got.HoldsLock() {
			t.Fatalf("%+v", got)
		}
		got, err = other.Stop(context.Background(), run.ID)
		jobsTestOK(t, err)
		if got.State != jobs.Unknown {
			t.Fatalf("%+v", got)
		}
	})
}

// Keep fixture definition hashes byte-for-byte identical to NewDefinition.
func sha256ForJobsTest(b []byte) []byte { s := sha256.Sum256(b); return s[:] }
