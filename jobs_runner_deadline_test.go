package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

// jobsDeadlineWait waits for a terminal run for up to wait.
func jobsDeadlineWait(t *testing.T, r *localJobsRunner, id string, wait time.Duration) jobs.Run {
	t.Helper()
	for until := time.Now().Add(wait); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		run, err := r.Get(id)
		jobsTestOK(t, err)
		if run.State.Terminal() {
			return run
		}
	}
	t.Fatal("run did not finish")
	return jobs.Run{}
}

// jobsDeadlineChild reads the PID a fake engine's child wrote, and kills it when the test ends
// whatever happens (it is this test's own process).
func jobsDeadlineChild(t *testing.T, run jobs.Run) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(string(jobsStopWaitFile(t, filepath.Join(run.ResultDir, "child.pid")))))
	jobsTestOK(t, err)
	t.Cleanup(func() { _ = unix.Kill(pid, unix.SIGKILL) })
	return pid
}

// The limit is enforced at the deadline even when the engine ignores TERM and a child keeps the
// engine's output open: TERM to the group, KILL after the grace, and the run is finished as timed
// out within seconds. When every process was in the run's group the stop is verified and the job's
// lock is released; a child that left the group is a survivor, the stop stays unverified, and the
// lock is kept.
func TestJobsDeadlineEnforced(t *testing.T) {
	_, psErr := jobsProcessTable()
	for _, escaped := range []bool{false, true} {
		name := map[bool]string{false: "child in group", true: "child left group"}[escaped]
		t.Run(name, func(t *testing.T) {
			if escaped && psErr != nil {
				t.Skipf("host forbids process enumeration: %v", psErr)
			}
			setsid := ""
			if escaped {
				setsid = `use POSIX; POSIX::setsid() >= 0 or die $!;`
			}
			// The child inherits the engine's stdout (the activity pipe) and holds it open.
			f := newJobsRunnerFixture(t, `cat >/dev/null
trap '' TERM
perl -e '`+setsid+` $SIG{TERM}="IGNORE"; open F, ">", $ENV{PTLN_JOB_RESULT_DIR}."/child.pid" or die $!; print F "$$"; close F; sleep 600' &
perl -e '$SIG{TERM}="IGNORE"; sleep 600'
`)
			f.r.runLimit = 4 * time.Second
			run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
			jobsTestOK(t, err)
			child := jobsDeadlineChild(t, run)
			run = jobsDeadlineWait(t, f.r, run.ID, 20*time.Second)
			var launch jobsLaunch
			jobsTestOK(t, readJobsJSON(filepath.Join(f.r.store.Dir(run.JobID, run.ID), "launch.json"), &launch))
			late := run.Ended.Sub(launch.Deadline)
			t.Logf("finished %s after the deadline", late)
			if late > 5*time.Second {
				t.Fatalf("finished %s after the deadline", late)
			}
			if run.State != jobs.TimedOut {
				t.Fatalf("state: %+v", run)
			}
			if !escaped {
				if jobsAlive(child) {
					t.Fatal("child survived KILL to the process group")
				}
				if run.StopVerified != (psErr == nil) || run.HoldsLock() == (psErr == nil) {
					t.Fatalf("verification: %+v", run)
				}
				return
			}
			found := slices.ContainsFunc(run.Leftover, func(p jobs.Process) bool { return p.PID == child && p.StartTime != "" })
			if !found || run.StopVerified || !run.HoldsLock() {
				t.Fatalf("escaped child: %+v", run)
			}
		})
	}
}

// An engine that wrote its result with `ptln jobs done` and then hangs is stopped after the result
// grace and the run ends by its result: succeeded, delivered, not timed out, lock released.
func TestJobsResultThenHang(t *testing.T) {
	f := newJobsRunnerFixture(t, `cat >/dev/null
ptln jobs done --status succeeded --summary done-then-hung || exit 3
trap '' TERM
perl -e '$SIG{TERM}="IGNORE"; open F, ">", $ENV{PTLN_JOB_RESULT_DIR}."/child.pid" or die $!; print F "$$"; close F; sleep 600'
`)
	f.r.runLimit = 2 * time.Minute
	f.r.resultGrace = time.Second
	start := time.Now()
	run, err := f.r.Start(context.Background(), f.d, jobs.StartOptions{})
	jobsTestOK(t, err)
	child := jobsDeadlineChild(t, run)
	run = jobsDeadlineWait(t, f.r, run.ID, 20*time.Second)
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("took %s", took)
	}
	if run.State != jobs.Succeeded || run.Result == nil || run.Result.Summary != "done-then-hung" || run.Reason != "" || run.HoldsLock() {
		t.Fatalf("%+v", run)
	}
	var phases []string
	for _, p := range run.Phases {
		phases = append(phases, p.Name)
	}
	if !slices.Contains(phases, "deliver") {
		t.Fatalf("not delivered: %v", phases)
	}
	if jobsAlive(child) {
		t.Fatal("hung engine still running")
	}
}

// Start times are read in UTC, so a time zone change during a run cannot make a survivor look
// gone (or one process look like two).
func TestJobsProcessTableUTC(t *testing.T) {
	bin := t.TempDir()
	jobsTestWrite(t, filepath.Join(bin, "ps"), "#!/bin/sh\ncase \"$*\" in *lstart*) echo \"1 $TZ x\" ;; *) echo '1 0 1' ;; esac\n")
	jobsTestOK(t, os.Chmod(filepath.Join(bin, "ps"), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TZ", "America/Chicago")
	out, err := jobsPSOutput("-A", "-o", "pid=,lstart=,command=")
	jobsTestOK(t, err)
	if strings.TrimSpace(string(out)) != "1 UTC x" {
		t.Fatalf("ps ran with %q", out)
	}
}

// The phone message and the missed slot both name the run holding the lock and how to release it.
func TestJobsBlockedWording(t *testing.T) {
	run := jobs.Run{ID: "abc", JobID: "local:/repo#digest", State: jobs.TimedOut, Leftover: []jobs.Process{{PID: 1}, {PID: 2}}}
	m := jobsBlockedMessage(run, "/repo", true, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))
	if m.Title != "job digest is blocked by run abc" || m.Text != "2 processes remain; `ptln jobs accept abc`" || m.Conversation != "jobs" {
		t.Fatalf("%+v", m)
	}
	if m = jobsBlockedMessage(run, "/repo", false, time.Now()); m.Text != "its processes could not be inspected; `ptln jobs accept abc`" {
		t.Fatal(m.Text)
	}
	if got := jobsHolderReason(run); got != "previous run abc (timed-out (unverified)) still holds the lock; release it with `ptln jobs accept abc`" {
		t.Fatal(got)
	}
	if got := jobsHolderReason(jobs.Run{ID: "r1", State: jobs.Running}); got != "previous run r1 is still running" {
		t.Fatal(got)
	}
}

// The blocked message reaches the phone, with an alert, while the jobs conversation is on.
func TestJobsBlockedAlertQueued(t *testing.T) {
	_, _, alerts := pushAlertFixture(t)
	jobsTestOK(t, writeSettings(loopSettings{RemotePushAddress: "https://push.test/send", RemoteIncluded: []string{"jobs"}}))
	run := jobs.Run{ID: "abc", JobID: "local:/repo#digest", State: jobs.TimedOut, Leftover: []jobs.Process{{PID: 1}}}
	jobsAlertBlocked(run, t.TempDir(), true)
	if n := alerts(); n != 1 {
		t.Fatalf("alerts=%d", n)
	}
}
