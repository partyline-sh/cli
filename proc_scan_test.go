package main

import (
	"testing"
	"time"
)

// A scan claims what is under a session's pane, keeps it when it detaches, drops it when it exits,
// never takes a reused PID for the process recorded, and never lists another user's process.

func docsPane() procPane {
	return procPane{ID: "%1", Session: "sess-docs", Name: "docs", Tab: "docs", Dir: "/work/docs", PID: 100}
}

func scanOnce(t *testing.T, f *fakeMachine, at time.Duration) procState {
	t.Helper()
	st, err := procScanNow(procBase.Add(at))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestProcScanClaimsDescendantsAtFirstStart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{cwd: map[int]string{101: "/work/docs", 102: "/work/docs/web"}}
	f.add(1, 0, -time.Hour, "/sbin/launchd")
	f.add(100, 50, 0, "claude")
	f.add(101, 100, time.Minute, "node server.js")
	f.add(102, 101, 2*time.Minute, "node --test")
	f.add(200, 50, 0, "zsh") // under no pane
	f.listen = "p101\nf20\nn*:3000\nf21\nn[::1]:3000\n"
	f.install(t)
	fakePanes(t, docsPane())
	// The session was open before the watcher started: its tree is claimed exactly as a new one's.
	st := scanOnce(t, f, 10*time.Minute)
	e, ok := findEntry(st, "sess-docs", 101)
	if !ok || e.Match != procStartedHere || len(e.Ports) != 1 || e.Ports[0] != 3000 || e.Dir != "/work/docs" || e.Detached {
		t.Fatalf("child: %+v %v", e, ok)
	}
	if e, ok := findEntry(st, "sess-docs", 102); !ok || e.Dir != "/work/docs/web" {
		t.Fatalf("grandchild: %+v %v", e, ok)
	}
	if _, ok := findEntry(st, "sess-docs", 200); ok {
		t.Fatal("a process under no pane was claimed")
	}
	if _, ok := findEntry(st, "sess-docs", 100); ok {
		t.Fatal("the pane's own process was listed")
	}
	if s := findSession(st, "sess-docs"); !s.Opened.Equal(procBase) {
		t.Errorf("opened %v: the pane process's start", s.Opened)
	}
	if loaded := procLoad(); findSession(loaded, "sess-docs") == nil || len(findSession(loaded, "sess-docs").Entries) != 2 {
		t.Fatalf("not kept on disk: %+v", loaded)
	}
}

func TestProcScanDetachedStaysUntilExit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{}
	f.add(100, 50, 0, "claude")
	f.add(101, 100, time.Minute, "redis-server")
	f.install(t)
	fakePanes(t, docsPane())
	scanOnce(t, f, 2*time.Minute)
	f.set(101, 1) // reparented to launchd
	st := scanOnce(t, f, 3*time.Minute)
	if e, ok := findEntry(st, "sess-docs", 101); !ok || !e.Detached {
		t.Fatalf("detached child: %+v %v", e, ok)
	}
	if _, ok := inBefore(st, 101); ok {
		t.Fatal("a detached child was listed as started before tracking too")
	}
	f.drop(101)
	if _, ok := findEntry(scanOnce(t, f, 4*time.Minute), "sess-docs", 101); ok {
		t.Fatal("an exited process is still listed")
	}
}

func TestProcScanReusedPIDIsNotClaimed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{}
	f.add(100, 50, 0, "claude")
	f.add(101, 100, time.Minute, "node server.js")
	f.install(t)
	fakePanes(t, docsPane())
	scanOnce(t, f, 2*time.Minute)
	f.drop(101)
	f.add(101, 1, 30*time.Minute, "node other.js") // the same PID, another process
	st := scanOnce(t, f, 31*time.Minute)
	if e, ok := findEntry(st, "sess-docs", 101); ok {
		t.Fatalf("a reused PID was kept as the recorded process: %+v", e)
	}
	if e, ok := inBefore(st, 101); !ok || e.Command != "node other.js" {
		t.Fatalf("the new process: %+v %v", e, ok)
	}
}

func TestProcScanClosedSessionLeavesItsEntries(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{}
	f.add(100, 50, 0, "claude")
	f.add(101, 100, time.Minute, "vite")
	f.install(t)
	panes := fakePanes(t, docsPane())
	scanOnce(t, f, 2*time.Minute)
	*panes = nil
	f.drop(100)
	f.set(101, 1)
	st := scanOnce(t, f, time.Hour)
	s := findSession(st, "sess-docs")
	if s == nil || s.open() || !s.Closed.Equal(procBase.Add(time.Hour)) || len(s.Entries) != 1 {
		t.Fatalf("closed session: %+v", s)
	}
	if left := procLeft(st); len(left) != 1 || left[0].Name != "docs" {
		t.Fatalf("left running: %+v", left)
	}
}

// Another user's orphan is never listed anywhere, not even as started before tracking.
func TestProcScanOtherUsersNeverListed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{cwd: map[int]string{300: "/work/docs"}}
	f.add(100, 50, 0, "claude")
	f.procs = append(f.procs, fakeProc{uid: me() + 1, pid: 300, ppid: 1, pgid: 300, start: procBase.Add(time.Minute), command: "postgres"})
	f.procs = append(f.procs, fakeProc{uid: me() + 1, pid: 301, ppid: 100, pgid: 301, start: procBase.Add(time.Minute), command: "sudo thing"})
	f.add(302, 1, time.Minute, "python3 -m http.server")
	f.install(t)
	fakePanes(t, docsPane())
	st := scanOnce(t, f, 5*time.Minute)
	for _, pid := range []int{300, 301} {
		if _, ok := inBefore(st, pid); ok {
			t.Errorf("another user's %d is in started before tracking", pid)
		}
		if _, ok := findEntry(st, "sess-docs", pid); ok {
			t.Errorf("another user's %d is on a list", pid)
		}
	}
	for _, asked := range f.asked {
		for _, pid := range asked {
			if pid == "300" || pid == "301" {
				t.Errorf("another user's folder was asked for: %v", asked)
			}
		}
	}
}

func TestProcScanMatchesOrphansByFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{cwd: map[int]string{201: "/work/docs/site", 202: "/work/shared", 203: "/work/docs"}}
	f.add(100, 50, 0, "claude")
	f.add(110, 50, 0, "codex")
	f.add(120, 50, 0, "claude")
	f.add(201, 1, 5*time.Minute, "npm run dev")   // in the docs folder, while docs was open
	f.add(202, 1, 5*time.Minute, "node watch.js") // a folder two sessions share
	f.add(203, 1, -2*time.Hour, "redis-server")   // started before the docs session opened
	f.listen = "p201\nf3\nn*:5173\n"              // 202 listens on nothing: its folder comes from the cwd call
	f.install(t)
	fakePanes(t, docsPane(),
		procPane{ID: "%2", Session: "sess-a", Name: "api one", Dir: "/work/shared", PID: 110},
		procPane{ID: "%3", Session: "sess-b", Name: "api two", Dir: "/work/shared", PID: 120})
	st := scanOnce(t, f, 10*time.Minute)
	if e, ok := findEntry(st, "sess-docs", 201); !ok || e.Match != procByFolder || e.Ports[0] != 5173 {
		t.Fatalf("folder match: %+v %v", e, ok)
	}
	e, ok := inBefore(st, 202)
	if !ok || len(e.Probably) != 2 || e.Dir != "/work/shared" {
		t.Fatalf("a shared folder's orphan: %+v %v", e, ok)
	}
	if _, ok := findEntry(st, "sess-a", 202); ok {
		t.Fatal("a shared folder's orphan was given to one session")
	}
	if _, ok := inBefore(st, 203); !ok {
		t.Fatal("an orphan older than the session was matched")
	}
	// The match holds on the next scan without asking for the folder again.
	scanOnce(t, f, 11*time.Minute)
	if n := f.calls["lsof-cwd"]; n != 1 {
		t.Errorf("folders asked %d times; cached by pid and start", n)
	}
}

// One scan with 500 processes runs one ps, one listening lsof and one cwd lsof.
func TestProcScanIsThreeCallsWhateverTheCount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := &fakeMachine{cwd: map[int]string{}}
	f.add(100, 50, 0, "claude")
	for pid := 1000; pid < 1500; pid++ {
		parent := 100
		if pid%2 == 0 {
			parent = 1
		}
		f.add(pid, parent, time.Minute, "worker")
		f.cwd[pid] = "/elsewhere"
	}
	f.install(t)
	t.Setenv("PATH", t.TempDir()) // no docker: its one call per scan is not what is counted here
	fakePanes(t, docsPane())
	scanOnce(t, f, 5*time.Minute)
	if f.calls["ps"] != 1 || f.calls["lsof-listen"] != 1 || f.calls["lsof-cwd"] != 1 || len(f.calls) != 3 {
		t.Fatalf("calls: %v", f.calls)
	}
}

func TestProcParseFixtures(t *testing.T) {
	ps := "  UID   PID  PPID  PGID    RSS STARTED                      COMMAND\n" +
		"  501   812     1   812  10240 Mon Dec  1 09:05:07 2026     /usr/local/bin/redis-server *:6379\n" +
		"    0     1     0     1   9000 Sun Nov 29 08:00:00 2026     /sbin/launchd\n"
	table := parsePSTable([]byte(ps), 501)
	if len(table) != 1 || table[812].Start != "2026-12-01T09:05:07Z" || table[812].Command != "/usr/local/bin/redis-server *:6379" || table[812].MemKB != 10240 {
		t.Fatalf("table: %+v", table)
	}
	listen := parseLsofListen([]byte("p812\nf6\nn*:6379\nf7\nn[::1]:6379\np900\nf4\nn127.0.0.1:8080\n"))
	if len(listen[812]) != 1 || listen[900][0] != 8080 {
		t.Fatalf("listen: %v", listen)
	}
	if cwd := parseLsofCwd([]byte("p812\nfcwd\nn/work/docs\n")); cwd[812] != "/work/docs" {
		t.Fatalf("cwd: %v", cwd)
	}
}
