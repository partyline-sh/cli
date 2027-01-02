package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Stopping signals only child processes these tests start themselves: each is started here, reaped
// here and killed in cleanup if still running. realSession is allowed only for that.

// ownChild is a process this test started, reaped as soon as it exits.
type ownChild struct {
	cmd   *exec.Cmd
	pid   int
	start string
	done  chan struct{}
}

func startOwn(t *testing.T, attr *syscall.SysProcAttr, script string) *ownChild {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.SysProcAttr = attr
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &ownChild{cmd: cmd, pid: cmd.Process.Pid, done: make(chan struct{})}
	// The script says ready once its traps are set; then it is safe to signal.
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "ready" {
		t.Fatalf("child said %q", line)
	}
	go func() { _ = cmd.Wait(); close(c.done) }()
	t.Cleanup(func() {
		if !c.exited() {
			_ = cmd.Process.Kill() // our own child
			<-c.done
		}
	})
	start, ok := procStartOf(c.pid)
	if !ok {
		t.Fatalf("no start time for own child %d", c.pid)
	}
	c.start = start
	return c
}

func (c *ownChild) exited() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *ownChild) waitExit(t *testing.T) {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(5 * time.Second):
		t.Fatalf("own child %d did not exit", c.pid)
	}
}

func (c *ownChild) entry(match string) procEntry {
	return procEntry{PID: c.pid, Start: c.start, Command: "sh test child", Match: match, MemMB: 5, Ports: []int{3000}}
}

const (
	sleeper   = `echo ready; exec sleep 60`
	stubborn  = `trap "" TERM; echo ready; while :; do sleep 0.1; done`
	groupMate = `echo ready; exec sleep 60`
)

// allowOwnSignals lets procKill through for the test's own children, and shortens the grace.
func allowOwnSignals(t *testing.T) {
	t.Helper()
	wasSession, wasGrace := realSession, procKillGrace
	t.Cleanup(func() { realSession, procKillGrace = wasSession, wasGrace })
	realSession = func() error { return nil }
	procKillGrace = 400 * time.Millisecond
}

func TestStopTermsThenKillsOnlyTheStubborn(t *testing.T) {
	allowOwnSignals(t)
	calm, hard := startOwn(t, nil, sleeper), startOwn(t, nil, stubborn)
	results := procStop([]procEntry{calm.entry(procStartedHere), hard.entry(procStartedHere)})
	calm.waitExit(t)
	hard.waitExit(t)
	if results[0].How != "SIGTERM" || results[1].How != "SIGKILL after 400ms" {
		t.Fatalf("results: %+v", results)
	}
	if line := procStopLine(results[1]); !strings.HasPrefix(line, "✓ stopped ") || !strings.HasSuffix(line, "(SIGKILL after 400ms)") {
		t.Errorf("line: %q", line)
	}
}

func TestStopSkipsAChangedStartTime(t *testing.T) {
	allowOwnSignals(t)
	c := startOwn(t, nil, sleeper)
	e := c.entry(procStartedHere)
	e.Start = "2001-01-01T00:00:00Z" // the PID now belongs to another process
	results := procStop([]procEntry{e})
	if !results[0].Gone || results[0].How != "" {
		t.Fatalf("results: %+v", results)
	}
	time.Sleep(100 * time.Millisecond)
	if c.exited() {
		t.Fatal("a process with another start time was signalled")
	}
	if line := procStopLine(results[0]); !strings.HasSuffix(line, "already gone") {
		t.Errorf("line: %q", line)
	}
}

// After SIGTERM the identity is checked again: a process that is no longer the one recorded gets
// no SIGKILL.
func TestStopKillsOnlyTheSameIdentity(t *testing.T) {
	allowOwnSignals(t)
	c := startOwn(t, nil, stubborn)
	calls := 0
	was := procIdentity
	t.Cleanup(func() { procIdentity = was })
	procIdentity = func(pid int, start string) bool {
		calls++
		return calls == 1 && was(pid, start) // replaced right after the SIGTERM
	}
	results := procStop([]procEntry{c.entry(procStartedHere)})
	if results[0].How != "SIGTERM" {
		t.Fatalf("results: %+v", results)
	}
	time.Sleep(100 * time.Millisecond)
	if c.exited() {
		t.Fatal("SIGKILL went to a process whose identity no longer matched")
	}
}

func TestStopSignalsOneProcessNeverItsGroup(t *testing.T) {
	allowOwnSignals(t)
	leader := startOwn(t, &syscall.SysProcAttr{Setpgid: true}, sleeper)
	mate := startOwn(t, &syscall.SysProcAttr{Setpgid: true, Pgid: leader.pid}, groupMate)
	procStop([]procEntry{leader.entry(procStartedHere)})
	leader.waitExit(t)
	time.Sleep(100 * time.Millisecond)
	if mate.exited() {
		t.Fatal("the unlisted process in the same group was signalled")
	}
}

func TestStopNeverWithoutTheLoginSession(t *testing.T) {
	c := startOwn(t, nil, sleeper) // realSession refuses under tests unless a test allows it
	results := procStop([]procEntry{c.entry(procStartedHere)})
	if results[0].Err == "" || c.exited() {
		t.Fatalf("signalled without realSession: %+v", results)
	}
}

// A container is stopped by its ID: one replaced under the same name is already gone.
func TestStopContainerByIDNeverByName(t *testing.T) {
	allowOwnSignals(t)
	log := fakeDockerPath(t)
	fake := filepath.SplitList(os.Getenv("PATH"))[1] // fakeDockerPath: the wrapper's folder, then the fake
	script := "#!/bin/sh\nif [ \"$1\" = ps ]; then echo newid0000; exit 0; fi\necho \"$@\" >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(fake, "docker"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	old := procEntry{Container: "oldid0000", Name: "db", Image: "postgres"}
	cur := procEntry{Container: "newid0000", Name: "db", Image: "postgres"}
	results := procStop([]procEntry{old, cur})
	if !results[0].Gone || results[1].How != "docker stop" {
		t.Fatalf("results: %+v", results)
	}
	if b, _ := os.ReadFile(log); string(b) != "stop newid0000\n" {
		t.Fatalf("docker ran: %q", b)
	}
	if got := procFreed(results); got != "Freed 0 MB + 1 container" {
		t.Errorf("freed: %q", got)
	}
}
