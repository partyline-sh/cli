package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Fixtures for process tracking: a process table as macOS ps prints it, lsof's -F output, and a
// count of every program a scan runs. Nothing here reads the machine's processes.

var procBase = time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

// fakeProc is one row of a fixture process table.
type fakeProc struct {
	uid, pid, ppid, pgid int
	start                time.Time
	command              string
	memKB                int64
}

// fakeMachine answers the collector's ps and lsof calls from fixtures and counts them.
type fakeMachine struct {
	procs  []fakeProc
	listen string            // lsof -F output for listening sockets
	cwd    map[int]string    // pid → folder, answered for the pids asked
	calls  map[string]int    // "ps", "lsof-listen", "lsof-cwd"
	asked  [][]string        // the pids of each cwd call
	extra  map[string]string // other programs' output (docker, by first argument)
}

func (f *fakeMachine) psOutput() string {
	var b strings.Builder
	b.WriteString("  UID   PID  PPID  PGID    RSS STARTED                      COMMAND\n")
	for _, p := range f.procs {
		uid := p.uid
		if uid < 0 {
			uid = 0
		}
		fmt.Fprintf(&b, "%5d %5d %5d %5d %6d %s %s\n", uid, p.pid, p.ppid, p.pgid, p.memKB, p.start.UTC().Format("Mon Jan _2 15:04:05 2006"), p.command)
	}
	return b.String()
}

// install puts the fixture in place of the machine for this test.
func (f *fakeMachine) install(t *testing.T) {
	t.Helper()
	f.calls = map[string]int{}
	was, wasCollect, wasTracker := procRun, procCollect, procTrackerMain
	t.Cleanup(func() { procRun, procCollect, procTrackerMain = was, wasCollect, wasTracker })
	procTrackerMain = newProcTracker()
	procCollect = procDarwin
	procRun = func(name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case name == "ps":
			f.calls["ps"]++
			return []byte(f.psOutput()), nil
		case name == "lsof" && strings.Contains(joined, "LISTEN"):
			f.calls["lsof-listen"]++
			return []byte(f.listen), nil
		case name == "lsof" && strings.Contains(joined, "cwd"):
			f.calls["lsof-cwd"]++
			pids := strings.Split(args[len(args)-1], ",")
			f.asked = append(f.asked, pids)
			var b strings.Builder
			for _, p := range pids {
				var pid int
				fmt.Sscan(p, &pid)
				if d, ok := f.cwd[pid]; ok {
					fmt.Fprintf(&b, "p%d\nfcwd\nn%s\n", pid, d)
				}
			}
			return []byte(b.String()), nil
		}
		name = filepath.Base(name)
		f.calls[name]++
		if out, ok := f.extra[name+" "+firstArg(args)]; ok {
			return []byte(out), nil
		}
		return nil, fmt.Errorf("%s: not in the fixture", name)
	}
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// me is this user's uid, as the fixture's own processes carry it.
func me() int { return os.Getuid() }

func (f *fakeMachine) add(pid, ppid int, at time.Duration, command string) {
	f.procs = append(f.procs, fakeProc{uid: me(), pid: pid, ppid: ppid, pgid: pid, start: procBase.Add(at), command: command, memKB: 20480})
}

func (f *fakeMachine) set(pid, ppid int) {
	for i := range f.procs {
		if f.procs[i].pid == pid {
			f.procs[i].ppid = ppid
		}
	}
}

func (f *fakeMachine) drop(pid int) {
	kept := f.procs[:0]
	for _, p := range f.procs {
		if p.pid != pid {
			kept = append(kept, p)
		}
	}
	f.procs = kept
}

// fakePanes stands in for tmux's pane list.
func fakePanes(t *testing.T, panes ...procPane) *[]procPane {
	t.Helper()
	list := append([]procPane(nil), panes...)
	was := procPanes
	t.Cleanup(func() { procPanes = was })
	procPanes = func() ([]procPane, bool) { return list, true }
	return &list
}

func findEntry(st procState, session string, pid int) (procEntry, bool) {
	for _, s := range st.Sessions {
		if s.ID != session {
			continue
		}
		for _, e := range s.Entries {
			if e.PID == pid && !e.isContainer() {
				return e, true
			}
		}
	}
	return procEntry{}, false
}

func findSession(st procState, id string) *procSession {
	for _, s := range st.Sessions {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func inBefore(st procState, pid int) (procEntry, bool) {
	for _, e := range st.Before {
		if e.PID == pid {
			return e, true
		}
	}
	return procEntry{}, false
}
