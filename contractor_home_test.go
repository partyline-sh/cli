package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These run real runners (this test binary, see loop_testhooks_test.go) in windows of a scratch
// tmux server whose environment is the first home's. The agents are `sh`: no engine is started.

// startSleeper starts a contractor for home that records its pid and sleeps, and waits for it.
func startSleeper(t *testing.T, home string) (*contractor, int) {
	t.Helper()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	c := &contractor{Parent: "pane:%0", Role: "builder", Engine: "stub:sh", Title: "sleep", Dir: dir,
		Argv: []string{"sh", "-c", "echo $$ > pid; sleep 300"}}
	if err := startContractor(c); err != nil {
		t.Fatal(err)
	}
	// However the test ends, the runner has finished writing before its home is removed.
	t.Cleanup(func() {
		t.Setenv("HOME", home)
		stopContractor(c.ID)
		waitContractor(t, home, c.ID, "failed")
	})
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, "pid")); err == nil && strings.TrimSpace(string(b)) != "" {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			return c, pid
		}
		if time.Now().After(deadline) {
			got, _ := loadContractor(c.ID)
			t.Fatalf("the contractor of %s did not start: %+v", home, got)
		}
	}
}

// waitContractor waits for home's record id to reach state and returns it.
func waitContractor(t *testing.T, home, id, state string) *contractor {
	t.Helper()
	t.Setenv("HOME", home)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, _ := loadContractor(id)
		if got != nil && got.State == state {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("contractor %s of %s did not become %s: %+v", id, home, state, got)
		}
	}
}

// waitRunnersGone returns once no `ptln _contractor` runner of a home under root is left. A
// runner outlives its record's last state: after it records the end it reconciles, which
// writes under its home, and it survives the hangup of its own session to do so. A test that
// removed its homes as soon as the record said "done" or "failed" met that write and failed
// with "directory not empty".
func waitRunnersGone(t *testing.T, root string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		out, err := exec.Command("ps", "-A", "-o", "pid=,args=").Output()
		if err != nil {
			t.Errorf("ps: %v", err)
			return
		}
		var left []string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, " _contractor ") && strings.Contains(line, root) {
				left = append(left, strings.TrimSpace(line))
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("contractor runners still running: %q", left)
			return
		}
	}
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d is still running", pid)
		}
	}
}

// A runner for the second home, on a server whose environment is the first home's, reads and
// finishes its own record with its own HOME, while the first home's contractor keeps running.
func TestContractorRunnerUsesItsOwnHome(t *testing.T) {
	tmuxTestServer(t, "ptln-test-contractor-runner")
	first, second := t.TempDir(), t.TempDir()
	// Registered before the contractors start, so it runs after their own cleanups stop them.
	t.Cleanup(func() { waitRunnersGone(t, filepath.Dir(first)) })
	a, pid := startSleeper(t, first)

	t.Setenv("HOME", second)
	out := filepath.Join(t.TempDir(), "home")
	b := &contractor{Parent: "pane:%0", Role: "builder", Engine: "stub:sh", Title: "home", Dir: t.TempDir(),
		Argv: []string{"sh", "-c", `printf %s "$HOME" > ` + out + `; echo finished`}}
	if err := startContractor(b); err != nil {
		t.Fatal(err)
	}
	if b.Session != contractorSession() || b.Session == a.Session {
		t.Errorf("sessions: the first home's %q, the second's %q", a.Session, b.Session)
	}
	if got := waitContractor(t, second, b.ID, "done"); got.Result != "finished" {
		t.Errorf("the second home's record: %+v", got)
	}
	if got, _ := os.ReadFile(out); string(got) != second {
		t.Errorf("the second home's agent ran with HOME %q, want %q", got, second)
	}
	if _, err := os.Stat(filepath.Join(first, ".partyline", "contractors", b.ID+".json")); err == nil {
		t.Error("the second home's record is in the first home")
	}
	// The second home's last contractor ended and its reaper ran; the first is untouched.
	contractorsReconcile()
	t.Setenv("HOME", first)
	contractorsReconcile()
	if got, _ := loadContractor(a.ID); got == nil || got.State != "running" || !contractorAlive(got) || syscall.Kill(pid, 0) != nil {
		t.Errorf("the first home's contractor did not keep running: %+v", got)
	}
}

// Stopping a contractor closes its window in the session it was started in: its agent ends, the
// other home's goes on, and a window id is not followed into another session.
func TestStopContractorClosesItsOwnSession(t *testing.T) {
	tmuxTestServer(t, "ptln-test-contractor-stop")
	first, second := t.TempDir(), t.TempDir()
	// Registered before the contractors start, so it runs after their own cleanups stop them.
	t.Cleanup(func() { waitRunnersGone(t, filepath.Dir(first)) })
	a, apid := startSleeper(t, first)
	b, bpid := startSleeper(t, second)
	if a.Session == "" || b.Session == "" || a.Session == b.Session {
		t.Fatalf("recorded sessions: %q and %q", a.Session, b.Session)
	}
	// The first home's window id on a record of the second's session is not alive and not stopped.
	t.Setenv("HOME", second)
	stray := fakeContractor(t, contractor{ID: "dd0001", State: "running", Window: a.Window, Session: b.Session})
	if a.Window != b.Window && contractorAlive(stray) {
		t.Error("a window of another session counts as alive")
	}
	stopContractor(stray.ID)
	_ = os.Remove(contractorPath(stray.ID))
	if syscall.Kill(apid, 0) != nil {
		t.Fatal("stopping a record of one session closed a window of another")
	}

	stopContractor(b.ID)
	waitGone(t, bpid)
	if got := waitContractor(t, second, b.ID, "failed"); got.Result != contractorHungUp || !contractorClosedOutside(got) {
		t.Errorf("a stopped contractor's record: %+v", got)
	}
	if sessionLive(b.Session) {
		t.Error("the stopped contractor's session is still there")
	}
	t.Setenv("HOME", first)
	if got, _ := loadContractor(a.ID); got == nil || got.State != "running" || !contractorAlive(got) {
		t.Fatalf("stopping the second home's contractor ended the first's: %+v", got)
	}
	stopContractor(a.ID)
	waitGone(t, apid)
	waitContractor(t, first, a.ID, "failed")
}
