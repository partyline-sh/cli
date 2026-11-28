package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

func jobsStopWaitFile(t *testing.T, path string) []byte {
	t.Helper()
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return b
		}
	}
	t.Fatalf("file never appeared: %s", path)
	return nil
}

func TestJobsRunnerStop(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("ignores TERM timeout=%t", timeout), func(t *testing.T) {
			f := newJobsRunnerFixture(t, `cat >/dev/null
trap 'exit 0' TERM
perl -e '$SIG{TERM}="IGNORE"; open F, ">", $ENV{PTLN_JOB_RESULT_DIR}."/child.pid" or die $!; print F "$$"; close F; while (1) { open H, ">", $ENV{PTLN_JOB_RESULT_DIR}."/heartbeat"; print H time; close H; select undef,undef,undef,0.03; }' &
wait
`)
			if timeout {
				f.r.runLimit = 1200 * time.Millisecond
			}
			run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
			jobsTestOK(t, err)
			pid, _ := strconv.Atoi(string(jobsStopWaitFile(t, filepath.Join(run.ResultDir, "child.pid"))))
			defer unix.Kill(pid, unix.SIGKILL)
			jobsStopWaitFile(t, filepath.Join(run.ResultDir, "heartbeat"))
			if timeout {
				run = jobsRunnerWait(t, f.r, run.ID)
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				run, err = f.r.Stop(ctx, run.ID)
				jobsTestOK(t, err)
			}
			expected := jobs.Stopped
			if timeout {
				expected = jobs.TimedOut
			}
			if run.State != expected || run.StopVerified || !run.HoldsLock() {
				t.Fatalf("%+v", run)
			}
			// The shell exits on TERM; the child must still receive KILL after grace.
			heartbeat := filepath.Join(run.ResultDir, "heartbeat")
			before, err := os.Stat(heartbeat)
			jobsTestOK(t, err)
			time.Sleep(150 * time.Millisecond)
			after, err := os.Stat(heartbeat)
			jobsTestOK(t, err)
			if !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("child still running after stop")
			}
			if _, err = f.r.Start(context.Background(), f.d, jobs.StartOptions{}); !errors.Is(err, jobs.ErrBusy) {
				t.Fatalf("lock: %v", err)
			}
			accepted, err := f.r.Accept(run.ID)
			jobsTestOK(t, err)
			if accepted.HoldsLock() {
				t.Fatal("accept retained lock")
			}
		})
	}
	t.Run("sampled detached child", func(t *testing.T) {
		if _, err := jobsProcessTable(); err != nil {
			t.Skipf("host forbids process enumeration: %v", err)
		}
		f := newJobsRunnerFixture(t, `cat >/dev/null
perl -MPOSIX -e 'open F, ">", $ENV{PTLN_JOB_RESULT_DIR}."/child.pid" or die $!; print F "$$"; close F; until (-e $ENV{PTLN_JOB_RESULT_DIR}."/detach") { select undef,undef,undef,0.02; } POSIX::setsid() >= 0 or die $!; chdir "/tmp" or die $!; open D, ">", $ENV{PTLN_JOB_RESULT_DIR}."/detached"; print D "yes"; close D; sleep 600;' &
wait
`)
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		pid, _ := strconv.Atoi(string(jobsStopWaitFile(t, filepath.Join(run.ResultDir, "child.pid"))))
		defer unix.Kill(pid, unix.SIGKILL)
		observedPath := filepath.Join(f.r.store.Dir(run.JobID, run.ID), "observed-processes.json")
		sampled := false
		for until := time.Now().Add(6 * time.Second); time.Now().Before(until); time.Sleep(30 * time.Millisecond) {
			var observed []jobsObservedProcess
			if readJobsJSON(observedPath, &observed) == nil {
				for _, p := range observed {
					if p.PID == pid && p.StartTime != "" {
						sampled = true
					}
				}
			}
			if sampled {
				break
			}
		}
		if !sampled {
			t.Fatal("child never sampled")
		}
		jobsTestWrite(t, filepath.Join(run.ResultDir, "detach"), "yes")
		jobsStopWaitFile(t, filepath.Join(run.ResultDir, "detached"))
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		run, err = f.r.Stop(ctx, run.ID)
		jobsTestOK(t, err)
		found := false
		for _, p := range run.Leftover {
			if p.PID == pid && p.StartTime != "" {
				found = true
			}
		}
		if !found || run.StopVerified || !run.HoldsLock() {
			t.Fatalf("detached child missing: %+v", run)
		}
	})
	t.Run("walk persists ancestry and checks identity", func(t *testing.T) {
		bin := t.TempDir()
		topology := filepath.Join(bin, "topology")
		identities := filepath.Join(bin, "identities")
		cwdFile := filepath.Join(bin, "cwds")
		root, child := os.Getpid(), os.Getppid()
		jobsTestWrite(t, topology, fmt.Sprintf("%d 1 %d\n%d %d %d\n", root, root, child, root, root))
		start := "Fri Nov 27 12:00:00 2026"
		jobsTestWrite(t, identities, fmt.Sprintf("%d %s engine\n%d %s detached command with spaces\n", root, start, child, start))
		jobsTestWrite(t, cwdFile, fmt.Sprintf("p%d\nn/tmp/observed-worktree\n", child))
		jobsTestWrite(t, filepath.Join(bin, "ps"), "#!/bin/sh\ncase \"$*\" in *lstart*) exec /bin/cat \"$JOB_TEST_IDENTITIES\" ;; *) exec /bin/cat \"$JOB_TEST_TOPOLOGY\" ;; esac\n")
		jobsTestWrite(t, filepath.Join(bin, "lsof"), "#!/bin/sh\nexec /bin/cat \"$JOB_TEST_CWDS\"\n")
		for _, name := range []string{"ps", "lsof"} {
			jobsTestOK(t, os.Chmod(filepath.Join(bin, name), 0700))
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		t.Setenv("JOB_TEST_TOPOLOGY", topology)
		t.Setenv("JOB_TEST_IDENTITIES", identities)
		t.Setenv("JOB_TEST_CWDS", cwdFile)
		path := filepath.Join(bin, "observed.json")
		tracker := jobsProcessTracker{seen: make(map[string]jobsObservedProcess), log: os.Stderr, path: path}
		tracker.sample(root)
		var observed []jobsObservedProcess
		jobsTestOK(t, readJobsJSON(path, &observed))
		if len(observed) != 2 {
			t.Fatalf("walk: %+v", observed)
		}
		// Reparenting cannot erase an earlier observation.
		jobsTestWrite(t, topology, fmt.Sprintf("%d 1 %d\n%d 1 %d\n", root, root, child, child))
		tracker.sample(root)
		jobsTestOK(t, readJobsJSON(path, &observed))
		if len(observed) != 2 {
			t.Fatalf("history: %+v", observed)
		}
		remaining := tracker.leftovers("/not-the-worktree")
		if len(remaining) != 2 {
			t.Fatalf("survivors: %+v", remaining)
		}
		// Reused PID with a different start time must not be called a survivor.
		jobsTestWrite(t, identities, fmt.Sprintf("%d %s engine\n%d Sat Nov 28 12:00:00 2026 unrelated\n", root, start, child))
		remaining = tracker.leftovers("/not-the-worktree")
		if len(remaining) != 1 || remaining[0].PID != root {
			t.Fatalf("reused PID: %+v", remaining)
		}
		if runtime.GOOS == "darwin" {
			// A process not identified as a surviving descendant is still listed by cwd.
			remaining = tracker.leftovers("/tmp/observed-worktree")
			if len(remaining) != 2 {
				t.Fatalf("cwd survivor: %+v", remaining)
			}
		}
	})

	t.Run("cwd boundaries and PID reuse", func(t *testing.T) {
		if !jobsInsideWorktree("/tmp/work", "/tmp/work/a") || jobsInsideWorktree("/tmp/work", "/tmp/work-other") {
			t.Fatal("cwd boundary")
		}
		a := jobsObservedProcess{PID: 42, StartTime: "first"}
		b := a
		b.StartTime = "second"
		if jobsProcessKey(a) == jobsProcessKey(b) {
			t.Fatal("PID reuse lost")
		}
	})
}

const jobsEngineTestHelp = `if [ "$1" = "--help" ] || [ "$2" = "--help" ]; then
 printf '%s\n' '--output-format --verbose --dangerously-skip-permissions --add-dir --json --sandbox --ignore-user-config --ignore-rules --strict-config'
 exit 0
fi
`

func TestJobsEngine(t *testing.T) {
	// Fake executables keep Check independent of installed engines and credentials.
	bin := t.TempDir()
	for _, engine := range []string{"codex", "claude"} {
		jobsTestWrite(t, filepath.Join(bin, engine), "#!/bin/sh\n"+jobsEngineTestHelp+"exit 0\n")
		jobsTestOK(t, os.Chmod(filepath.Join(bin, engine), 0700))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, engine := range []string{"codex", "claude"} {
		for mask := 0; mask < 16; mask++ {
			t.Run(fmt.Sprintf("%s/%d", engine, mask), func(t *testing.T) {
				d := jobs.Definition{Coordination: jobsTestCoord(), Job: jobsTestJob("engine")}
				d.Job.Engine = engine
				for i, c := range []jobs.Capability{jobs.CapReadRepo, jobs.CapWriteWorktree, jobs.CapNetwork, jobs.CapFull} {
					if mask&(1<<i) != 0 {
						d.Job.Capabilities = append(d.Job.Capabilities, c)
					}
				}
				r := newLocalJobsRunner(t.TempDir(), jobs.Store{Root: t.TempDir()})
				supported := d.Has(jobs.CapFull) || (engine == "codex" && d.Has(jobs.CapWriteWorktree))
				err := r.Check(d)
				if !supported {
					if !errors.Is(err, jobs.ErrUnsupported) {
						t.Fatalf("unsupported: %v", err)
					}
					return
				}
				jobsTestOK(t, err)
				cmd, err := r.command(d, "/result path", "/worktree", "/repo")
				jobsTestOK(t, err)
				if engine == "claude" {
					want := []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--dangerously-skip-permissions", "--add-dir", "/result path"}
					if !reflect.DeepEqual(cmd.Args, want) {
						t.Fatalf("%q", cmd.Args)
					}
				} else {
					args := strings.Join(cmd.Args, "\n")
					for _, arg := range []string{"exec", "--json", `approval_policy="never"`, "--ignore-user-config", "--ignore-rules", "-"} {
						if !strings.Contains(args, arg) {
							t.Fatalf("missing %q: %q", arg, cmd.Args)
						}
					}
					if d.Has(jobs.CapFull) {
						if !strings.Contains(args, "danger-full-access") || strings.Contains(args, "workspace-write") {
							t.Fatal(args)
						}
					} else {
						for _, arg := range []string{"workspace-write", "--add-dir\n/result path", fmt.Sprintf("sandbox_workspace_write.network_access=%t", d.Has(jobs.CapNetwork)), "sandbox_workspace_write.writable_roots=[]", "exclude_slash_tmp=true", "exclude_tmpdir_env_var=true", `web_search="disabled"`, `"/repo"={trust_level="untrusted"}`} {
							if !strings.Contains(args, arg) {
								t.Fatalf("missing %q: %s", arg, args)
							}
						}
					}
				}
			})
		}
	}
	t.Run("full needs exact approval", func(t *testing.T) {
		f := newJobsRunnerFixture(t, "exit 0")
		f.r.engineCommand = nil
		f.d.Job.Capabilities = []jobs.Capability{jobs.CapFull}
		for _, engine := range []string{"codex", "claude"} {
			f.d.Job.Engine = engine
			if _, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{}); !errors.Is(err, jobs.ErrNotApproved) {
				t.Fatalf("full: %v", err)
			}
		}
	})
	t.Run("adapter launches through supervisor", func(t *testing.T) {
		f := newJobsRunnerFixture(t, jobsRunnerSuccess)
		jobsTestWrite(t, filepath.Join(bin, "codex"), "#!/bin/sh\n"+jobsEngineTestHelp+"printf '%s\\n' \"$@\" > \"$PTLN_JOB_RESULT_DIR/args\"\n"+jobsRunnerSuccess)
		jobsTestOK(t, os.Chmod(filepath.Join(bin, "codex"), 0700))
		f.r.engineCommand = nil
		f.d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree}
		jobsTestOK(t, f.r.approvals.Approve(f.d))
		run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
		jobsTestOK(t, err)
		run = jobsRunnerWait(t, f.r, run.ID)
		if run.State != jobs.Succeeded {
			t.Fatalf("%+v", run)
		}
		args := string(jobsStopWaitFile(t, filepath.Join(run.ResultDir, "args")))
		if !strings.Contains(args, "--add-dir\n"+run.ResultDir+"\n") {
			t.Fatal(args)
		}
	})
	t.Run("older engine refused", func(t *testing.T) {
		jobsTestWrite(t, filepath.Join(bin, "codex"), "#!/bin/sh\necho 'old version'\n")
		d := jobs.Definition{Coordination: jobsTestCoord(), Job: jobsTestJob("engine")}
		d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree}
		r := newLocalJobsRunner(t.TempDir(), jobs.Store{})
		if err := r.Check(d); !errors.Is(err, jobs.ErrUnsupported) {
			t.Fatalf("old engine: %v", err)
		}
	})

	t.Run("unknown capability refused", func(t *testing.T) {
		d := jobs.Definition{Coordination: jobsTestCoord(), Job: jobsTestJob("engine")}
		d.Job.Capabilities = []jobs.Capability{jobs.CapFull, "unknown"}
		r := newLocalJobsRunner(t.TempDir(), jobs.Store{})
		if err := r.Check(d); !errors.Is(err, jobs.ErrUnsupported) {
			t.Fatal(err)
		}
	})
}

// Explicitly opt in: this spends a real engine request and needs host sandbox
// support, authentication and network access.
func TestJobsEngineRealCodex(t *testing.T) {
	if os.Getenv("PTLN_JOBS_REAL_CODEX") != "1" {
		t.Skip("manual smoke: set PTLN_JOBS_REAL_CODEX=1")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip(err)
	}
	f := newJobsRunnerFixture(t, "")
	f.r.engineCommand = nil
	f.r.runLimit = 30 * time.Second
	prompt := "Write a succeeded result.json using the supervisor contract, with summary smoke passed. Do no other work."
	jobsTestWrite(t, filepath.Join(f.repo, "prompt.md"), prompt)
	f.d.PromptSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(prompt)))
	f.d.Job.Capabilities = []jobs.Capability{jobs.CapWriteWorktree}
	jobsTestOK(t, f.r.approvals.Approve(f.d))
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	for until := time.Now().Add(40 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		run, err = f.r.Get(run.ID)
		jobsTestOK(t, err)
		if run.State.Terminal() {
			break
		}
	}
	log, _ := os.ReadFile(run.LogPath)
	t.Logf("engine observations (no descendant assumption): %s", log)
	var observed []jobsObservedProcess
	_ = readJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "observed-processes.json"), &observed)
	t.Logf("observed: %+v", observed)
	if strings.Contains(string(log), "failed to initialize in-process app-server client: Operation not permitted") {
		t.Skip("manual smoke blocked: host sandbox denies Codex app-server initialization")
	}
	if strings.Contains(string(log), "401 Unauthorized") {
		t.Skip("manual smoke blocked: no usable Codex authentication in test environment")
	}
	if run.State != jobs.Succeeded || run.Result == nil {
		t.Fatalf("real codex: %+v", run)
	}
}
