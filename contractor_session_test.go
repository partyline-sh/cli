package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// realHomeIs makes home the one the user database gives for the rest of the test.
func realHomeIs(t *testing.T, home string) {
	t.Helper()
	old := contractorRealHome
	t.Cleanup(func() { contractorRealHome = old })
	contractorRealHome = func() string { return home }
}

// sleeperSession opens session on the scratch server with one window nobody has a record of.
func sleeperSession(t *testing.T, session string) string {
	t.Helper()
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{window_id}", "-s", session, "sleep", "60").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func sessionLive(session string) bool { return tmuxCmd("has-session", "-t", "="+session).Run() == nil }

// Two homes of one OS user on one tmux server: the home under the real home keeps "contractors"
// with the argv it always had, any other gets a name of its own, names itself to its runner, and
// its reaper never closes the first's session.
func TestContractorSessionIsPerStateDir(t *testing.T) {
	lookup := contractorRealHome
	tmuxTestServer(t, "ptln-test-contractor-homes")
	real, other := t.TempDir(), t.TempDir()
	realHomeIs(t, real)

	t.Setenv("HOME", real)
	c := &contractor{ID: "aa0001", Dir: "/work"}
	run := []string{selfExe(), "_contractor", "aa0001"}
	if got := contractorSession(); got != "contractors" {
		t.Fatalf("the default home's session is %q", got)
	}
	if got := contractorRunner(c.ID); !reflect.DeepEqual(got, run) {
		t.Errorf("the default home's runner: %q", got)
	}
	want := append([]string{"new-session", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-s", "contractors", "-n", "aa0001", "-c", "/work", "--"}, run...)
	if got := contractorLaunch(c, contractorSession(), false); !reflect.DeepEqual(got, want) {
		t.Errorf("the first contractor's window:\n%q\nwant\n%q", got, want)
	}
	want = append([]string{"new-window", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-t", "contractors:", "-n", "aa0001", "-c", "/work", "--"}, run...)
	if got := contractorLaunch(c, contractorSession(), true); !reflect.DeepEqual(got, want) {
		t.Errorf("a later contractor's window:\n%q\nwant\n%q", got, want)
	}
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", link)
	if got := contractorSession(); got != "contractors" {
		t.Errorf("the real home through a symlink got %q", got)
	}
	t.Setenv("HOME", real)
	first := sleeperSession(t, contractorSession())
	fakeContractor(t, contractor{ID: "aa0001", State: "running", Window: first, Session: contractorSession()})

	t.Setenv("HOME", other)
	name := contractorSession()
	if !regexp.MustCompile(`^contractors-[0-9a-f]{8}$`).MatchString(name) || name != contractorSession() {
		t.Fatalf("another home's session is %q", name)
	}
	if strings.HasPrefix(name, tmuxSessionName) {
		t.Errorf("%q starts with %q", name, tmuxSessionName)
	}
	if got := contractorRunner("bb0002"); !reflect.DeepEqual(got, []string{selfExe(), "_contractor", "bb0002", other}) {
		t.Errorf("another home's runner does not name its home: %q", got)
	}
	if got := lookup(); got == other || got == real {
		t.Errorf("the real home followed $HOME: %q", got)
	}
	// Its state is empty: nothing of its own is live, and its reaper leaves the first's session.
	if contractorSessionLive() {
		t.Error("the second home takes the first's session for its own")
	}
	contractorsReconcile()
	killContractorSession(0)
	own := sleeperSession(t, name)
	fakeContractor(t, contractor{ID: "bb0002", State: "done", Ended: time.Now(), Window: own, Session: name})
	killContractorSession(0)
	if sessionLive(name) {
		t.Error("the second home did not reap its own session")
	}
	t.Setenv("HOME", real)
	if !contractorSessionLive() || !contractorAlive(&contractor{Window: first, Session: "contractors"}) {
		t.Error("the second home closed the first's session")
	}
}

// The reaper closes its session only when every window in it is on one of this home's records;
// with all of them known and nothing running it closes it, as it always did.
func TestReaperLeavesWindowsItDoesNotOwn(t *testing.T) {
	tmuxTestServer(t, "ptln-test-contractor-reaper")
	home := t.TempDir()
	t.Setenv("HOME", home)
	realHomeIs(t, home) // the measured case: both homes use the name "contractors"
	session := contractorSession()
	win := sleeperSession(t, session)

	killContractorSession(0)
	if !sessionLive(session) {
		t.Fatal("a reaper with no records closed a session holding a window it does not know")
	}
	// The watcher's tick, with a finished chip still shown so the reconcile gets as far as reaping.
	fakeContractor(t, contractor{ID: "cc0001", State: "done", Ended: time.Now()})
	contractorsReconcile()
	if !sessionLive(session) {
		t.Fatal("a reconcile closed a session holding a window it does not know")
	}
	// The same window id on a record of another session is not this session's window.
	fakeContractor(t, contractor{ID: "cc0002", State: "done", Ended: time.Now(), Window: win, Session: "contractors-0badf00d"})
	killContractorSession(0)
	if !sessionLive(session) {
		t.Fatal("another session's record made the window ours")
	}
	fakeContractor(t, contractor{ID: "cc0003", State: "done", Ended: time.Now(), Window: win, Session: session})
	killContractorSession(1)
	if !sessionLive(session) {
		t.Fatal("the session was closed with a contractor running")
	}
	if !contractorSessionOurs(session, loadContractors()) {
		t.Fatal("a session of known windows is not ours")
	}
	contractorsReconcile()
	if sessionLive(session) {
		t.Error("a session whose every window is known was not closed with its last contractor")
	}
	// A record from before sessions were recorded is known by its window id alone.
	win = sleeperSession(t, session)
	fakeContractor(t, contractor{ID: "cc0004", State: "done", Ended: time.Now(), Window: win})
	killContractorSession(0)
	if sessionLive(session) {
		t.Error("a window known from an older record kept the session")
	}
}
