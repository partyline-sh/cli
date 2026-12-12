//go:build darwin

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Split out of daemon_service_test.go because the tray is a macOS menubar app: trayLabel and
// trayAppName live in tray_service.go / tray_bundle.go, both //go:build darwin. Without this tag
// the root package DOES NOT COMPILE on Linux — `go vet ./...` and `go test ./...` both fail with
// "undefined: trayLabel".
//
// That was true on main and nobody knew, because Go was never vetted or tested on Linux in CI:
// `go test ./...` ran only from release.yml on a tag. The gate added in ci.yml caught it on its
// first run. The daemon tests it was extracted from stay untagged on purpose — they assert the
// systemd unit names, which is the half that matters most on Linux.

// The tray is per control plane for the same reason the daemon is — and with the same hard rule
// that production names never move. A renamed bundle orphans the running app and the Login Items
// entry; a renamed label orphans the LaunchAgent.
func TestTrayNameIsFixedWhateverTheEnvironment(t *testing.T) {
	isolateInstance(t)
	// There is no control plane, so nothing an instance URL says may rename the tray: a stale
	// PARTYLINE_API or a saved account from before the teardown must not fork a second bundle.
	for _, v := range []string{"", "https://partyline.sh", "https://staging.partyline.sh"} {
		t.Setenv("PARTYLINE_API", v)
		if got := trayLabel(); got != "sh.partyline.tray" {
			t.Errorf("PARTYLINE_API=%q: tray label = %s", v, got)
		}
		if got := trayAppName(); got != "Partyline" {
			t.Errorf("PARTYLINE_API=%q: bundle = %s", v, got)
		}
	}
	// The bundle name becomes a `pgrep -f` pattern (tray_wake.go). Regex metacharacters there would
	// silently match nothing, and the reap would quietly stop working.
	if strings.ContainsAny(trayAppName(), "()[]{}.*+?|^$\\ ") {
		t.Errorf("bundle name %q contains a regex metacharacter — pgrep -f would misbehave", trayAppName())
	}
}

// isolateInstance gives a test its own HOME so it cannot see or disturb the real install.
func isolateInstance(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
}

// fakeLaunchctl records launchctl calls; loaded answers `print`, and bootstrap fails while
// failBootstraps > 0 (launchd's exit 5 while a bootout settles).
type fakeLaunchctl struct {
	calls          []string
	loaded         bool
	failBootstraps int
	disabled       bool // print-disabled names the tray as disabled
}

func stubLaunchctl(t *testing.T) *fakeLaunchctl {
	t.Helper()
	f := &fakeLaunchctl{}
	prev, prevPause := trayLaunchctl, trayPause
	t.Cleanup(func() { trayLaunchctl, trayPause = prev, prevPause })
	trayPause = func(time.Duration) {}
	trayLaunchctl = func(args ...string) (string, error) {
		f.calls = append(f.calls, args[0])
		switch args[0] {
		case "print":
			if !f.loaded {
				return "Could not find service", errors.New("exit status 113")
			}
			return "gui/501/sh.partyline.tray = {\n\tstate = running\n\tpid = 4242\n}\n", nil
		case "bootstrap":
			if f.failBootstraps > 0 {
				f.failBootstraps--
				return "Bootstrap failed: 5: Input/output error", errors.New("exit status 5")
			}
			f.loaded = true
		case "bootout":
			f.loaded = false
		case "print-disabled":
			if f.disabled {
				return "disabled services = {\n\t\"sh.partyline.tray\" => disabled\n}\n", nil
			}
			return "disabled services = {\n}\n", nil
		}
		return "", nil
	}
	return f
}

func writeTrayPlist(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(trayPlistPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trayPlistPath(), []byte(trayPlist("/x/ptln-tray")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An installed login item that launchd does not have is loaded; one that is loaded, one not
// installed, and a tray the person turned off are left alone.
func TestTrayEnsureLoaded(t *testing.T) {
	isolateInstance(t)
	f := stubLaunchctl(t)
	trayEnsureLoaded()
	if strings.Join(f.calls, " ") != "" {
		t.Fatalf("no plist: launchctl %v", f.calls)
	}
	writeTrayPlist(t)
	trayEnsureLoaded()
	if strings.Join(f.calls, " ") != "print bootstrap" || !f.loaded {
		t.Fatalf("installed, not loaded: launchctl %v", f.calls)
	}
	f.calls = nil
	trayEnsureLoaded()
	if strings.Join(f.calls, " ") != "print" {
		t.Fatalf("loaded: launchctl %v", f.calls)
	}
	f.calls, f.loaded = nil, false
	if err := setTrayOptOut(true); err != nil {
		t.Fatal(err)
	}
	trayEnsureLoaded()
	if len(f.calls) != 0 {
		t.Fatalf("turned off: launchctl %v", f.calls)
	}
}

// The watcher checks at most every trayEnsureEvery.
func TestTrayEnsureTickIsRateLimited(t *testing.T) {
	isolateInstance(t)
	f := stubLaunchctl(t)
	writeTrayPlist(t)
	tick := trayEnsureTick()
	tick()
	trayEnsureWait()
	f.loaded = false // unloaded again at once: not checked until the interval has passed
	tick()
	trayEnsureWait()
	if strings.Join(f.calls, " ") != "print bootstrap" {
		t.Fatalf("launchctl %v", f.calls)
	}
}

// bootstrap right after bootout fails with exit 5 while launchd settles: it is tried again rather
// than leaving the plist written and nothing loaded.
func TestTrayBootstrapRetriesExit5(t *testing.T) {
	isolateInstance(t)
	f := stubLaunchctl(t)
	writeTrayPlist(t)
	f.failBootstraps = 2
	if err := trayBootstrap(); err != nil || !f.loaded {
		t.Fatalf("err %v, loaded %v, calls %v", err, f.loaded, f.calls)
	}
	f.loaded, f.failBootstraps = false, 99
	if err := trayBootstrap(); err == nil {
		t.Fatal("a bootstrap that never loads reported success")
	}
}

// Under go test the real launchctl is never run, nor anything that stops a tray or a service.
func TestLoginSessionUntouchedFromTests(t *testing.T) {
	if _, err := trayLaunchctl("print", "gui/0/none"); err == nil {
		t.Fatal("launchctl ran from a test")
	}
	if err := runRelayServiceCommands(t.Context(), [][]string{{"launchctl", "print", "gui/0/none"}, {"systemctl", "--user", "status"}}); err == nil || !strings.Contains(err.Error(), "not touched from tests") {
		t.Fatalf("relay service commands ran from a test: %v", err)
	}
	isolateInstance(t)
	writeTrayPlist(t)
	if err := trayOff(); err == nil {
		t.Fatal("tray off ran from a test")
	}
	if err := trayOn(); err == nil {
		t.Fatal("tray on ran from a test")
	}
	if !trayInstalled() || !trayAutoStartAllowed() {
		t.Fatal("a refused tray off changed this home's files")
	}
}

// Only HOME equal to the login home may act on the login session.
func TestSessionHomeCheck(t *testing.T) {
	login := t.TempDir()
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(login, link); err != nil {
		t.Fatal(err)
	}
	for home, ok := range map[string]bool{login: true, login + "/": true, link: true, t.TempDir(): false, filepath.Join(login, "sub"): false} {
		if err := sessionHomeCheck(home, login); (err == nil) != ok {
			t.Errorf("HOME %s: %v", home, err)
		}
	}
}

// With the login item installed, waking the tray loads the job, clears every other tray but the
// job's own, and asks launchd to start it; it starts no tray of its own.
func TestTrayWakeUsesTheJob(t *testing.T) {
	isolateInstance(t)
	f := stubLaunchctl(t)
	var kept []int
	prev := trayReap
	t.Cleanup(func() { trayReap = prev })
	trayReap = func(keep int) { kept = append(kept, keep) }
	if trayWakeJob() {
		t.Fatal("no plist: the job was used")
	}
	writeTrayPlist(t)
	if !trayWakeJob() || len(kept) != 1 || kept[0] != 4242 || f.calls[len(f.calls)-1] != "kickstart" {
		t.Fatalf("reaped keeping %v, launchctl %v", kept, f.calls)
	}
}

// The tray's lock names no one while nobody holds it, whatever pid is written in it.
func TestTrayLockHolderNeedsTheLockHeld(t *testing.T) {
	isolateInstance(t)
	if err := os.MkdirAll(filepath.Dir(trayLockPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trayLockPath(), []byte("4242\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pid := trayLockHolder(); pid != 0 {
		t.Fatalf("an unheld lock named pid %d", pid)
	}
}

// The login item restarts a tray that crashed, not one that exited on its own (another held the
// lock, or Quit): KeepAlive true respawned a second tray every ten seconds.
func TestTrayPlistRestartsOnlyAfterACrash(t *testing.T) {
	p := trayPlist("/x/ptln-tray")
	if !strings.Contains(p, "<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>") || strings.Contains(p, "<key>KeepAlive</key><true/>") {
		t.Fatalf("plist:\n%s", p)
	}
}

// The stray-tray reap asks pgrep for this user's processes whose command line is exactly this
// install's tray executable, and never runs as root.
func TestTrayReapIsThisUsersExactTray(t *testing.T) {
	var asked [][]string
	prevPgrep, prevSession, prevEuid := trayPgrep, realSession, trayEuid
	t.Cleanup(func() { trayPgrep, realSession, trayEuid = prevPgrep, prevSession, prevEuid })
	realSession = func() error { return nil }
	trayPgrep = func(args ...string) string { asked = append(asked, args); return "" }
	reapStrayTrays(0)
	want := []string{"-U", strconv.Itoa(os.Getuid()), "-x", "-f", trayAppExe()}
	if len(asked) != 1 || strings.Join(asked[0], " ") != strings.Join(want, " ") {
		t.Fatalf("pgrep %v, want %v", asked, want)
	}
	asked = nil
	trayEuid = func() int { return 0 }
	reapStrayTrays(0)
	if len(asked) != 0 {
		t.Fatalf("as root: pgrep %v", asked)
	}
}

// The login home comes from the user database by uid, never from $HOME.
func TestLoginHomeIgnoresHOME(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home, err := loginHome()
	if err != nil {
		t.Skip("no user database entry here: ", err)
	}
	if home == os.Getenv("HOME") {
		t.Fatalf("login home %s is $HOME", home)
	}
}

// Migrating an older login item changes only its KeepAlive key: the PATH and every other value it
// was installed with stay as they were.
func TestTrayPlistMigrationEditsOnlyKeepAlive(t *testing.T) {
	isolateInstance(t)
	old := strings.Replace(trayPlist("/x/ptln-tray"), "<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>", "<key>KeepAlive</key><true/>", 1)
	old = strings.Replace(old, "<key>PATH</key><string>", "<key>PATH</key><string>/installed/by/hand:", 1)
	if err := os.MkdirAll(filepath.Dir(trayPlistPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trayPlistPath(), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if !trayMigratePlist() {
		t.Fatal("an older plist was not migrated")
	}
	got, _ := os.ReadFile(trayPlistPath())
	want := strings.Replace(old, "<key>KeepAlive</key><true/>", "<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>", 1)
	if string(got) != want {
		t.Fatalf("migrated plist:\n%s\nwant:\n%s", got, want)
	}
	if trayMigratePlist() {
		t.Fatal("a current plist was migrated again")
	}
}

// A bootstrap that fails (the login item turned off in System Settings) does not hold the watcher's
// tick: the check runs on its own and waits longer after each failure, and `ptln tray` says why.
func TestTrayEnsureBacksOffAndSaysDisabled(t *testing.T) {
	isolateInstance(t)
	f := stubLaunchctl(t)
	writeTrayPlist(t)
	f.failBootstraps = 1 << 30
	f.disabled = true
	clock := time.Now()
	prevNow := trayNow
	t.Cleanup(func() { trayNow = prevNow })
	trayNow = func() time.Time { return clock }
	tick := trayEnsureTick()
	start := time.Now()
	tick()
	trayEnsureWait()
	if time.Since(start) > time.Second {
		t.Fatalf("the tick waited %s", time.Since(start))
	}
	bootstraps := func() int { return strings.Count(strings.Join(f.calls, " "), "bootstrap") }
	first := bootstraps()
	if first == 0 {
		t.Fatal("no bootstrap was tried")
	}
	clock = clock.Add(trayEnsureEvery + time.Second)
	tick()
	trayEnsureWait()
	if bootstraps() != first {
		t.Fatalf("tried again after %s, before the back-off", trayEnsureEvery)
	}
	clock = clock.Add(trayEnsureEvery * 2)
	tick()
	trayEnsureWait()
	if bootstraps() == first {
		t.Fatal("never tried again")
	}
	if got := trayStatusNote(); !strings.Contains(got, "disabled in System Settings") {
		t.Fatalf("status note %q", got)
	}
}
