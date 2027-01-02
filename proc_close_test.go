package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// Closing from the computer stops what the session started; the phone's closes, a rolled back
// start and a pane that dies leave it running. Only the test's own children are signalled.

// closeFixture: the docs pane (fake process 100) with the given own children in the fixture table.
func closeFixture(t *testing.T) (*fakeMachine, *[]procPane) {
	t.Helper()
	allowOwnSignals(t)
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{cwd: map[int]string{}}
	f.add(100, 50, 0, "claude")
	f.install(t)
	t.Setenv("PATH", t.TempDir()+":/usr/bin:/bin") // no docker
	return f, fakePanes(t, docsPane())
}

func (f *fakeMachine) own(c *ownChild, ppid int) {
	at, _ := time.Parse(time.RFC3339, c.start)
	f.procs = append(f.procs, fakeProc{uid: me(), pid: c.pid, ppid: ppid, pgid: c.pid, start: at, command: "sleep 60", memKB: 4096})
}

// closer stands in for closing the pane: it takes it out of the pane list.
func closer(panes *[]procPane, closed *int) func() error {
	return func() error {
		*closed++
		*panes = nil
		return nil
	}
}

func TestCloseStopsAChildStartedSinceTheLastScan(t *testing.T) {
	f, panes := closeFixture(t)
	if _, err := procScanNow(time.Now()); err != nil { // the last periodic scan: nothing under the pane
		t.Fatal(err)
	}
	late := startOwn(t, nil, sleeper)
	f.own(late, 100)
	closed := 0
	results, err := procCloseSession("%1", closer(panes, &closed))
	if err != nil || closed != 1 || len(results) != 1 || results[0].How != "SIGTERM" {
		t.Fatalf("close: %+v %v closed=%d", results, err, closed)
	}
	late.waitExit(t)
}

func TestCloseStopsADetachedChildButNotAFolderMatch(t *testing.T) {
	f, panes := closeFixture(t)
	det := startOwn(t, nil, sleeper)
	f.own(det, 100)
	if _, err := procScanNow(time.Now()); err != nil {
		t.Fatal(err)
	}
	f.set(det.pid, 1) // detached: no longer under the pane
	orphan := startOwn(t, nil, sleeper)
	f.own(orphan, 1)
	f.cwd[orphan.pid] = "/work/docs/site"         // in the session's folder, started while it was open
	f.procs[0].start = time.Now().Add(-time.Hour) // the pane process: the session opened an hour ago
	closed := 0
	if _, err := procCloseSession("%1", closer(panes, &closed)); err != nil {
		t.Fatal(err)
	}
	det.waitExit(t)
	time.Sleep(100 * time.Millisecond)
	if orphan.exited() {
		t.Fatal("a folder match was stopped by a close")
	}
	st := procLoad()
	if e, ok := findEntry(st, "sess-docs", orphan.pid); !ok || e.Match != procByFolder {
		t.Fatalf("the folder match is not left running on the closed session: %+v %v", e, ok)
	}
}

func TestCloseThatFailsStopsNothing(t *testing.T) {
	f, _ := closeFixture(t)
	c := startOwn(t, nil, sleeper)
	f.own(c, 100)
	if _, err := procCloseSession("%1", func() error { return errors.New("not closed") }); err == nil {
		t.Fatal("the close's error was lost")
	}
	time.Sleep(100 * time.Millisecond)
	if c.exited() {
		t.Fatal("a failed close stopped what the session started")
	}
}

// The phone's close and a rolled back start only take the pane away: the next scan leaves what the
// session started running, listed as left running.
func TestPhoneAndRollbackClosesLeaveItRunning(t *testing.T) {
	f, panes := closeFixture(t)
	c := startOwn(t, nil, sleeper)
	f.own(c, 100)
	if _, err := procScanNow(time.Now()); err != nil {
		t.Fatal(err)
	}
	*panes = nil // the pane closed some other way
	f.set(c.pid, 1)
	st, err := procScanNow(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if c.exited() {
		t.Fatal("a close that was not from the computer stopped something")
	}
	if left := procLeft(st); len(left) != 1 || left[0].Entries[0].PID != c.pid {
		t.Fatalf("left running: %+v", left)
	}
	// And in the source: exactly the Sessions tab's x and the web Boundaries close call the cleanup.
	files, _ := os.ReadDir(".")
	var callers []string
	for _, f := range files {
		name := f.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "proc_close.go" {
			continue
		}
		if b, _ := os.ReadFile(name); strings.Contains(string(b), "procCloseSession(") {
			callers = append(callers, name)
		}
	}
	if strings.Join(callers, " ") != "boundary_web_session.go tmux_menu_tui.go" {
		t.Fatalf("procCloseSession is called from %v", callers)
	}
}

func TestClosePlanNamesWhatStops(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := procSave(stopState()); err != nil {
		t.Fatal(err)
	}
	if got := procStopsText("%1"); got != "Closing it stops 1 running (1 matched by folder or compose is left alone)." {
		t.Fatalf("plan text: %q", got)
	}
	if got := procStopsText("%9"); got != "" {
		t.Fatalf("a pane with nothing: %q", got)
	}
}
