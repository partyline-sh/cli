package main

import (
	"bytes"
	"sort"
	"strings"
	"testing"
	"time"
)

// Choosing what ptln ps stop stops, and its confirmation; only the test's own children are signalled.

func stopState() procState {
	return procState{
		Sessions: []*procSession{
			{ID: "s1", Name: "docs", Pane: "%1", Opened: procBase, Entries: []procEntry{
				{PID: 101, Start: "a", Command: "node server.js", Match: procStartedHere},
				{PID: 102, Start: "b", Command: "npm run dev", Match: procByFolder},
			}},
			{ID: "s2", Name: "api", Opened: procBase, Closed: procBase.Add(time.Hour), Entries: []procEntry{
				{PID: 201, Start: "c", Command: "redis-server", Match: procStartedHere, Detached: true},
				{PID: 202, Start: "d", Command: "vite", Match: procByFolder},
				{Container: "cafe1234", Name: "db", Image: "postgres", Match: procByCompose},
			}},
		},
		Before: []procEntry{{PID: 4242, Start: "e", Command: "next dev"}},
	}
}

func pids(entries []procEntry) []int {
	var out []int
	for _, e := range entries {
		out = append(out, e.PID)
	}
	return out
}

func TestStopTargetsLeaveMatchesUnlessNamed(t *testing.T) {
	st := stopState()
	if got, note, _ := psStopTargets(st, "docs", false); len(got) != 1 || got[0].PID != 101 || !strings.Contains(note, "1 matched") {
		t.Errorf("session: %v %q", pids(got), note)
	}
	if got, note, _ := psStopTargets(st, "", true); len(got) != 1 || got[0].PID != 201 || !strings.Contains(note, "2 matched") {
		t.Errorf("--left: %v %q", pids(got), note)
	}
	if got, _, _ := psStopTargets(st, "102", false); len(got) != 1 || got[0].Match != procByFolder {
		t.Errorf("a folder match named by pid: %v", pids(got))
	}
	if got, _, _ := psStopTargets(st, "4242", false); len(got) != 1 {
		t.Errorf("started before tracking, named: %v", pids(got))
	}
	if got, _, _ := psStopTargets(st, "cafe", false); len(got) != 1 || got[0].Container != "cafe1234" {
		t.Errorf("container by ID start: %+v", got)
	}
	if _, _, err := psStopTargets(st, "9999", false); err == nil {
		t.Error("a pid on no list was accepted")
	}
	stop, matched := procStoppable(st.Sessions[1].Entries)
	if len(stop) != 1 || matched != 2 {
		t.Errorf("stoppable: %v %d", pids(stop), matched)
	}
	// Authorising takes the stored entry: an identity on no list is refused.
	ok, refused := procAuthorize(st, []procEntry{{PID: 101, Start: "a"}, {PID: 101, Start: "z"}, {PID: 4242, Start: "e"}}, false)
	if len(ok) != 1 || ok[0].Command != "node server.js" || len(refused) != 2 {
		t.Errorf("authorize: %v refused %v", pids(ok), pids(refused))
	}
}

// psStopFixture: the docs pane (a fake process 100) with two own children on its list.
func psStopFixture(t *testing.T) (*fakeMachine, []*ownChild) {
	t.Helper()
	allowOwnSignals(t)
	t.Setenv("HOME", t.TempDir())
	wasPhone := remoteCommandInPhonePane
	t.Cleanup(func() { remoteCommandInPhonePane = wasPhone })
	remoteCommandInPhonePane = func() bool { return false }
	kids := []*ownChild{startOwn(t, nil, sleeper), startOwn(t, nil, sleeper)}
	f := &fakeMachine{}
	f.add(100, 50, 0, "claude")
	for _, k := range kids {
		at, _ := time.Parse(time.RFC3339, k.start)
		f.procs = append(f.procs, fakeProc{uid: me(), pid: k.pid, ppid: 100, pgid: k.pid, start: at, command: "sleep 60", memKB: 10240})
	}
	f.install(t)
	t.Setenv("PATH", t.TempDir()+":/usr/bin:/bin") // no docker
	fakePanes(t, docsPane())
	return f, kids
}

// pidless replaces the children's pids, which differ on every run.
func pidless(out string, kids []*ownChild) string {
	kids = append([]*ownChild(nil), kids...)
	sort.Slice(kids, func(i, j int) bool { return kids[i].pid < kids[j].pid }) // the order the list prints
	for i, k := range kids {
		out = strings.ReplaceAll(out, itoa(k.pid), "<pid"+itoa(i+1)+">")
	}
	return out
}

func TestPsStopAsksAndReports(t *testing.T) {
	_, kids := psStopFixture(t)
	var out bytes.Buffer
	if err := psStopRun([]string{"docs"}, strings.NewReader("n\n"), &out); err != nil {
		t.Fatal(err)
	}
	if kids[0].exited() || !strings.HasSuffix(out.String(), "Nothing stopped.\n") {
		t.Fatalf("answered no:\n%s", out.String())
	}
	psGolden(t, "ps-stop-ask.golden", pidless(out.String(), kids))
	out.Reset()
	if err := psStopRun([]string{"docs"}, strings.NewReader("y\n"), &out); err != nil {
		t.Fatal(err)
	}
	kids[0].waitExit(t)
	kids[1].waitExit(t)
	psGolden(t, "ps-stop-yes.golden", pidless(out.String(), kids))
}

func TestPsStopYesDoesNotAsk(t *testing.T) {
	_, kids := psStopFixture(t)
	var out bytes.Buffer
	if err := psStopRun([]string{itoa(kids[1].pid), "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	kids[1].waitExit(t)
	if strings.Contains(out.String(), "[y/N]") || kids[0].exited() {
		t.Fatalf("--yes:\n%s", out.String())
	}
}

func TestPsStopRefusedInAPhonePane(t *testing.T) {
	_, kids := psStopFixture(t)
	remoteCommandInPhonePane = func() bool { return true }
	err := psStopRun([]string{"docs", "--yes"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "phone") || kids[0].exited() {
		t.Fatalf("from a phone pane: %v", err)
	}
	// Listing is allowed there.
	if err := psRun(nil, &bytes.Buffer{}); err != nil {
		t.Fatalf("ptln ps in a phone pane: %v", err)
	}
}
