//go:build darwin

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"partyline.sh/partyline/internal/api"
)

// tray_service.go — the tray's lifecycle. AUTOMATIC BY DEFAULT.
//
// The tray starts itself whenever the daemon or the session manager starts. It is NOT something you
// have to remember to turn on: an icon you must opt into is an icon most people never see, which
// defeats the entire point of a visibility surface.
//
// So the marker file here is an OPT-OUT (tray.off), not an opt-in. Absent = the tray auto-starts.
// `ptln tray off` writes it and is respected everywhere; `ptln tray on` clears it and additionally
// installs a LaunchAgent so the icon is present even when nothing else is running.
//
// Deliberately a SEPARATE agent from the daemon's (sh.partyline.daemon): the tray is a UI convenience
// and the daemon does the work. Quitting the tray must never stop your runs, and stopping the daemon
// must not remove the icon that tells you it stopped.
//
// darwin-only by build tag — the tray itself is macOS-only (GNOME dropped legacy tray support), so
// there's nothing to install elsewhere and `ptln tray` isn't offered there at all.

// Per control plane, for the same reason the daemon's unit is (daemon_service.go): the agent bakes
// the environment, so one label means a staging install silently replaces the production one.
// trayLabel is the tray's launchd label. One per machine: there used to be one per control plane,
// derived from the instance URL, and there is no control plane any more.
func trayLabel() string { return "sh.partyline.tray" }

// trayOptOutPath marks "do not auto-start the tray". An OPT-OUT by design — see the file comment.
func trayOptOutPath() string { return filepath.Join(stateDir(), "tray.off") }

// trayAutoStartAllowed reports whether we may bring the icon up on our own. True unless the operator
// explicitly said no.
func trayAutoStartAllowed() bool {
	_, err := os.Stat(trayOptOutPath())
	return err != nil
}

func setTrayOptOut(off bool) error {
	p := trayOptOutPath()
	if off {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		return os.WriteFile(p, []byte("off\n"), 0o600)
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func trayPlistPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", trayLabel()+".plist")
}

// trayBinary resolves the ptln-tray executable — it ships in the same archive, so it sits next to the
// running CLI. Falls back to PATH for a manually-placed build. "" when it genuinely isn't installed.
func trayBinary() string {
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		cand := filepath.Join(filepath.Dir(exe), "ptln-tray")
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath("ptln-tray"); err == nil {
		return p
	}
	return ""
}

func trayInstalled() bool {
	_, err := os.Stat(trayPlistPath())
	return err == nil
}

// trayPlist renders the login item. KeepAlive brings the icon back if the process dies (a crash, a
// signal); a tray that exits on its own, because another holds the lock or the person chose Quit,
// is not started again, so launchd never respawns a second tray in a loop. RunAtLoad starts it now
// and at every login. PATH is inherited from the installing shell because the tray
// shells out to `ptln` for everything it does — a LaunchAgent's default PATH would not find it.
func trayPlist(bin string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key><array><string>%s</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>EnvironmentVariables</key><dict>
    <key>PATH</key><string>%s</string>
%s  </dict>
</dict>
</plist>
`, trayLabel(), xmlEsc(bin), xmlEsc(os.Getenv("PATH")), trayEnvExtra())
}

// trayEnvExtra carries PARTYLINE_API into the unit when it is set. Without it an installed staging
// tray would start with an empty environment at login and quietly report on PRODUCTION — an icon
// that lies about which fleet you are looking at is worse than no icon.
func trayEnvExtra() string {
	// PTLN_BIN is unconditional: the tray must call the ptln that INSTALLED it, not whatever PATH
	// happens to resolve to at login. Without it a staging tray reports the production CLI.
	out := fmt.Sprintf("    <key>PTLN_BIN</key><string>%s</string>\n", xmlEsc(selfExe()))
	if v := strings.TrimSpace(os.Getenv("PARTYLINE_API")); v != "" {
		out += fmt.Sprintf("    <key>PARTYLINE_API</key><string>%s</string>\n", xmlEsc(v))
	}
	return out
}

func trayOn() error {
	if err := realSession(); err != nil {
		return err
	}
	if err := setTrayOptOut(false); err != nil {
		return err
	}
	bin := ensureTrayApp() // the login item must launch the BUNDLE, or the app loses its identity
	if bin == "" {
		return fmt.Errorf("ptln-tray isn't installed next to ptln — reinstall partyline (it ships in the same archive)")
	}
	p := trayPlistPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(trayPlist(bin)), 0o644); err != nil {
		return err
	}
	// bootout first so a reinstall picks up a new binary path instead of leaving the old job loaded.
	// bootout returns before launchd has finished removing the job, and a bootstrap sent in that
	// window fails with exit 5 (Input/output error): the plist was written and nothing was loaded,
	// so KeepAlive never applied and the tray stayed gone until the next login. Wait for the job to
	// go, then load it, trying again while launchd is still settling.
	return trayReload()
}

// trayReload loads the plist again: bootout, wait for the job to go, bootstrap.
func trayReload() error {
	_, _ = trayLaunchctl("bootout", trayJob())
	for i := 0; i < 30 && trayLoaded(); i++ {
		trayPause(100 * time.Millisecond)
	}
	return trayBootstrap()
}

func trayJob() string { return fmt.Sprintf("gui/%d/%s", os.Getuid(), trayLabel()) }

// trayLaunchctl runs launchctl and returns what it printed. A variable, so tests record what would
// run; the real one goes through hostCommand, which refuses under `go test` and from any HOME but
// the login home (realSession).
var trayLaunchctl = func(args ...string) (string, error) {
	out, err := hostCommand("launchctl", args...).CombinedOutput()
	return string(out), err
}

var trayPause = time.Sleep

// trayLoaded: launchd has the tray's job loaded.
func trayLoaded() bool { _, err := trayLaunchctl("print", trayJob()); return err == nil }

// trayJobPID is the pid of the tray launchd runs for the job, 0 when it runs none.
func trayJobPID() int {
	out, err := trayLaunchctl("print", trayJob())
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && strings.TrimSpace(k) == "pid" {
			if pid, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return pid
			}
		}
	}
	return 0
}

// trayBootstrap loads the login item, retrying the exit 5 launchd gives while a bootout settles.
func trayBootstrap() error {
	var err error
	for i := 0; i < 5; i++ {
		if _, err = trayLaunchctl("bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), trayPlistPath()); err == nil || trayLoaded() {
			return nil
		}
		trayPause(500 * time.Millisecond)
	}
	return fmt.Errorf("launchctl bootstrap failed: %w", err)
}

// trayEnsureLoaded loads the login item when the tray is allowed, its plist is installed and
// launchd does not have it: KeepAlive only keeps a LOADED job alive. Never when the person turned
// the tray off (`ptln tray off` also removes the plist). It reports whether the job is loaded.
func trayEnsureLoaded() bool {
	if !trayAutoStartAllowed() || !trayInstalled() {
		return true // nothing to load
	}
	if trayLoaded() {
		return true
	}
	err := trayBootstrap()
	trayNoteDisabled(err != nil && trayDisabledInSettings())
	return err == nil
}

// trayEnsureEvery is how often the watcher checks that the login item is loaded; after a failed
// load it waits twice as long each time, up to trayEnsureMax.
const (
	trayEnsureEvery = 5 * time.Minute
	trayEnsureMax   = 6 * time.Hour
)

var (
	trayNow     = time.Now
	trayEnsures sync.WaitGroup // the checks in flight; tests wait on it (trayEnsureWait)
)

func trayEnsureWait() { trayEnsures.Wait() }

// trayEnsureTick is the watcher's check (watcher_tick.go). It runs beside the tick, never in it:
// a failing bootstrap retries for seconds.
func trayEnsureTick() func() {
	var mu sync.Mutex
	var next time.Time
	wait, running := trayEnsureEvery, false
	return func() {
		mu.Lock()
		defer mu.Unlock()
		if running || trayNow().Before(next) {
			return
		}
		running = true
		trayEnsures.Add(1)
		go func() {
			defer trayEnsures.Done()
			ok := trayEnsureLoaded()
			mu.Lock()
			defer mu.Unlock()
			running = false
			if ok {
				wait = trayEnsureEvery
			} else {
				wait = min(wait*2, trayEnsureMax)
			}
			next = trayNow().Add(wait)
		}()
	}
}

// trayDisabledInSettings: the person turned the login item off (System Settings > General > Login
// Items & Extensions), which launchd answers with a failed bootstrap.
func trayDisabledInSettings() bool {
	out, err := trayLaunchctl("print-disabled", fmt.Sprintf("gui/%d", os.Getuid()))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `"`+trayLabel()+`"`) && (strings.Contains(line, "=> disabled") || strings.Contains(line, "=> true")) {
			return true
		}
	}
	return false
}

func trayDisabledPath() string { return filepath.Join(stateDir(), "tray-disabled") }

func trayNoteDisabled(on bool) {
	if on {
		_ = os.WriteFile(trayDisabledPath(), []byte("disabled\n"), 0o600)
	} else {
		_ = os.Remove(trayDisabledPath())
	}
}

// trayStatusNote is what `ptln tray` adds when the login item could not be loaded.
func trayStatusNote() string {
	if _, err := os.Stat(trayDisabledPath()); err != nil {
		return ""
	}
	return "  the tray login item is disabled in System Settings (General > Login Items & Extensions); turn Partyline on there"
}

// trayMigratePlist changes an older login item's KeepAlive in place, leaving every other value
// (PATH and the rest, written by the shell that installed it) as it is. True when it changed it.
func trayMigratePlist() bool {
	b, err := os.ReadFile(trayPlistPath())
	const old, cur = "<key>KeepAlive</key><true/>", "<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>"
	if err != nil || !strings.Contains(string(b), old) {
		return false
	}
	return os.WriteFile(trayPlistPath(), []byte(strings.Replace(string(b), old, cur, 1)), 0o644) == nil
}

// trayOff is a REAL off switch: it stops the running icon, removes the login item, AND records the
// opt-out so the session manager stops bringing it back. Without that last part "off" would
// last only until the next `ptln llms`.
//
// It stops only this home's tray: the job by its label, and the process that holds this home's
// tray lock, by the pid it wrote there. It used to `pkill -f ptln-tray`, every tray of every
// home, and from a scratch HOME it unloaded the person's real one; it now refuses outside the
// login home (realSession).
func trayOff() error {
	if err := realSession(); err != nil {
		return err
	}
	_, _ = trayLaunchctl("bootout", trayJob())
	if err := os.Remove(trayPlistPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	if pid := trayLockHolder(); pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGTERM) // take the current icon down now, not at reboot
	}
	return setTrayOptOut(true)
}

// trayLockPath is the lock the tray holds for its life (cmd/ptln-tray: lockSingleInstance), with
// its pid written in it.
func trayLockPath() string { return filepath.Join(api.ConfigDir(), "tray.lock") }

// trayLockHolder is the pid of the tray holding this home's lock, 0 when none holds it. The pid in
// the file counts only while the lock is held, so a stale pid of an exited tray is never signalled.
var trayLockHolder = func() int {
	f, err := os.OpenFile(trayLockPath(), os.O_RDWR, 0)
	if err != nil {
		return 0
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return 0 // nobody holds it
	}
	b, _ := os.ReadFile(trayLockPath())
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 || pid == os.Getpid() {
		return 0
	}
	return pid
}

// trayMain is `ptln tray [on|off]` — prints status with no argument.
func trayMain(args []string) {
	if len(args) == 0 {
		switch {
		case trayBinary() == "":
			fmt.Println("tray: unavailable — ptln-tray isn't on this machine")
			fmt.Println("  it ships with partyline; reinstall to get it")
		case !trayAutoStartAllowed():
			fmt.Println("tray: off — you turned it off; `ptln tray on` brings it back")
		case trayInstalled():
			fmt.Println("tray: on — always running (login item installed)")
			if note := trayStatusNote(); note != "" {
				fmt.Println(note)
			}
		default:
			fmt.Println("tray: on — starts automatically with the session manager")
			fmt.Println("  `ptln tray on` also keeps it running when neither is up")
		}
		return
	}
	switch args[0] {
	case "on":
		if err := trayOn(); err != nil {
			fatal(err)
		}
		fmt.Println("✓ tray on — the icon is in your menu bar and returns at login")
	case "off":
		if err := trayOff(); err != nil {
			fatal(err)
		}
		fmt.Println("✓ tray off — icon removed and it won't come back on its own")
		fmt.Println("  your sessions are unaffected")
	default:
		fatal(fmt.Errorf("usage: ptln tray [on|off]"))
	}
}

func xmlEsc(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// trayRefreshMain is `ptln _tray-refresh`, run by the new binary after an update: it rebuilds
// Partyline.app around the new ptln-tray and restarts the login item in place. kickstart -k
// restarts the loaded job without unloading it; bootout and bootstrap again could fail to load it
// back (launchctl exit 5) and leave no tray. A login item that is installed but not loaded is
// loaded: before, nothing did, and the tray stayed gone.
func trayRefreshMain() {
	if !trayAutoStartAllowed() || ensureTrayApp() == "" {
		return
	}
	// A login item written by an older version keeps the tray alive whatever its exit, which
	// respawned a second tray every ten seconds while another held the lock. Rewrite that one, and
	// load it again; any other is left as `ptln tray on` wrote it.
	if trayMigratePlist() {
		_ = trayReload()
		return
	}
	if trayLoaded() {
		_, _ = trayLaunchctl("kickstart", "-k", trayJob())
		return
	}
	trayEnsureLoaded()
}
