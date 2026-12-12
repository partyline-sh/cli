//go:build darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// reapStrayTrays SIGTERMs every ptln-tray already running, so a wake converges to EXACTLY one icon. The
// tray's own flock now holds correctly (cmd/ptln-tray: the lock file is kept for the process lifetime),
// so a simultaneous wake can't double up — but flock does NOTHING about trays that were ALREADY
// orphaned: a daemon/mux restart (every `ptln update`) leaves its old child tray running under PID 1,
// and pre-fix binaries never held the lock at all. Reaping before we spawn is the deterministic cleanup
// for both. Best-effort: no pgrep, nothing to kill, a kill that fails — we still spawn our one below.
func reapStrayTrays(keep int) {
	if realSession() != nil || trayEuid() == 0 {
		return // another HOME's command, or root, must not take down the person's tray
	}
	// This user's trays whose command line is exactly this install's tray executable (the bundle
	// is one per machine: trayAppName). It used to match any process of any user whose command
	// line contained "/Contents/MacOS/ptln-tray".
	out := trayPgrep("-U", strconv.Itoa(os.Getuid()), "-x", "-f", trayAppExe())
	self := os.Getpid()
	for _, f := range strings.Fields(out) {
		pid, e := strconv.Atoi(f)
		if e != nil || pid == self || pid == keep {
			continue
		}
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
}

// trayPgrep runs pgrep and returns what it printed; "" when nothing matched. A variable for tests.
var trayPgrep = func(args ...string) string {
	out, _ := exec.Command("pgrep", args...).Output()
	return string(out)
}

var trayEuid = os.Geteuid

// wakeTray starts the menu bar companion if it's installed and not already showing.
//
// Called when the session manager opens AND when the daemon starts — the two moments this machine
// begins doing work worth watching. AUTOMATIC: nobody should have to remember a command to get the
// icon, because an icon you must opt into is one most people never see.
//
// `ptln tray off` is honored here, so the opt-out is real rather than lasting until the next launch.
//
// ONE TRAY, always. This never owns an icon of its own — it starts the SHARED process, and the tray's
// own flock makes a duplicate launch exit silently. So calling this when a tray is already running
// (from the LaunchAgent, or a previous `ptln llms`) is a harmless no-op.
//
// Entirely best-effort: no tray binary, no display, spawn fails — the session manager carries on
// exactly as before. A UI convenience must never be able to block the actual work.
// wakeTray is a variable so the test binary can replace it: a test that runs `ptln llms` (as
// TestTmuxRequiredExit does) otherwise reaped the person's real tray and spawned one from its scratch
// HOME, on every macOS test run.
var wakeTray = wakeTrayNow

// trayWakeJob starts the login item's tray instead of one of our own: true when the job is
// installed and loaded, after every other tray has been cleared and launchd asked to start its
// own if it is not running.
func trayWakeJob() bool {
	if !trayInstalled() {
		return false
	}
	trayEnsureLoaded()
	if !trayLoaded() {
		return false
	}
	trayReap(trayJobPID())
	_, _ = trayLaunchctl("kickstart", trayJob())
	return true
}

// trayReap is reapStrayTrays; a variable so tests record it.
var trayReap = reapStrayTrays

func wakeTrayNow() {
	if !trayAutoStartAllowed() {
		return // the operator ran `ptln tray off` — "off" has to mean off
	}
	// From any HOME but the login home (a scratch home, a test), no tray is woken and none reaped:
	// the tray and its login item belong to the person's session (session_guard.go).
	if realSession() != nil {
		return
	}
	// Launch the BUNDLED executable, not the bare binary: running outside Partyline.app costs the
	// process its identity, and notifications fall back to being attributed to something else.
	bin := ensureTrayApp()
	if bin == "" {
		return
	}
	// With the login item installed, launchd's job is THE tray. A tray started here beside it held
	// the lock, the job's tray exited, and launchd kept scheduling it again. So load the job, clear
	// every other tray, and ask launchd to start its own if it is not running.
	if trayWakeJob() {
		return
	}
	// Clear any tray already up (an orphan from a restarted daemon/mux, or a stale pre-fix binary)
	// BEFORE spawning, so we converge to exactly one. Our fresh tray then holds the (now-working) flock.
	trayReap(0)
	cmd := exec.Command(bin)
	cmd.Stdout, cmd.Stderr = nil, nil
	cmd.Dir = filepath.Dir(bin)
	// Hand the tray OUR binary path. It shells out to ptln for every value it displays, and a bare
	// "ptln" from PATH resolves to whatever is installed system-wide — so a staging daemon's tray
	// would otherwise report the production CLI's version, account and web URLs.
	cmd.Env = append(os.Environ(), "PTLN_BIN="+selfExe())
	if err := cmd.Start(); err != nil {
		return
	}
	_ = cmd.Process.Release() // detach: the tray outlives this CLI invocation
	_ = os.Getpid()
}
