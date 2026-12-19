package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// The contractor session belongs to one state directory. One tmux server can serve two Partyline
// homes (a test build run under another HOME, a second account's state), and a reaper that saw no
// contractor in its own records used to close the one session they shared, with the other home's
// builders and reviewers in it. So the session's name follows the state directory, the reaper
// closes only a session whose every window it has a record of, and each contractor records the
// session it was started in.
//
// Not adopted: a contractor started by an older version under a non-default home lives in the
// old shared session ("contractors") and has no session on its record. It finishes there, found
// by its window id alone, and this home neither renames nor reaps that session.

// contractorSessionBase is the session's name for the default home, unchanged so an upgrade does
// not orphan running contractors. It must not start with "ptln": tmux matches a session target by
// prefix when no session has the exact name, so with only this session left every `-t ptln` would
// land in it.
const contractorSessionBase = "contractors"

// contractorRealHome is the OS user's home from the user database, "" when it has no entry. Not
// $HOME: stateDir follows $HOME, so two processes each started with their own HOME would both
// take themselves for the default. (A static Linux build falls back to $HOME for a user the
// passwd file does not list; the reaper's window check is what protects such a machine.)
var contractorRealHome = sync.OnceValue(func() string {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return ""
	}
	return u.HomeDir
})

// resolvedDir is p absolute with its symlinks followed, as far as it exists.
func resolvedDir(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		return filepath.Join(r, filepath.Base(p))
	}
	return filepath.Clean(p)
}

// contractorDefaultHome is whether this process's state directory is the one under the real home.
func contractorDefaultHome() bool {
	home := contractorRealHome()
	return home != "" && resolvedDir(stateDir()) == resolvedDir(filepath.Join(home, ".partyline"))
}

// contractorSession is the name of this home's contractor session: every reader and writer of the
// name calls it. "contractors" for the default home, "contractors-<8 hex>" of the resolved state
// directory for any other.
func contractorSession() string {
	if contractorDefaultHome() {
		return contractorSessionBase
	}
	sum := sha256.Sum256([]byte(resolvedDir(stateDir())))
	return contractorSessionBase + "-" + hex.EncodeToString(sum[:4])
}

// contractorRunner is the command a contractor's window runs. A window inherits the tmux server's
// environment, which is that of whichever home started the server, so a home that is not the
// default names itself: the runner reads that before anything else (contractorEntry).
func contractorRunner(id string) []string {
	run := []string{selfExe(), "_contractor", id}
	if home, err := os.UserHomeDir(); err == nil && !contractorDefaultHome() {
		run = append(run, home)
	}
	return run
}

// contractorLaunch is the tmux command that opens c's window in session, which is created with
// its first contractor.
func contractorLaunch(c *contractor, session string, live bool) []string {
	args := []string{"new-window", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-t", session + ":", "-n", c.ID, "-c", c.Dir, "--"}
	if !live {
		args = []string{"new-session", "-d", "-P", "-F", "#{window_id}\t#{pane_id}", "-s", session, "-n", c.ID, "-c", c.Dir, "--"}
	}
	return append(args, contractorRunner(c.ID)...)
}

// contractorEntry is `ptln _contractor <id> [<home>]`: it takes the launching home before the
// record is looked for. Without one the launcher was the default home, so an inherited HOME that
// is some other home's gives way to the real one.
func contractorEntry(args []string) {
	if len(args) > 1 {
		_ = os.Setenv("HOME", args[1])
	} else if home := contractorRealHome(); home != "" && !contractorDefaultHome() {
		_ = os.Setenv("HOME", home)
	}
	contractorMain(args[0])
}

// target is c's window as a tmux target, inside the session it was started in. A record from
// before sessions were recorded has only its window id.
func (c *contractor) target() string {
	if c.Session == "" {
		return c.Window
	}
	return "=" + c.Session + ":" + c.Window
}

// stopContractor closes a running contractor's window; its runner ends the agent's process group.
var stopContractor = func(id string) {
	if c, err := loadContractor(id); err == nil && c.State == "running" && c.Window != "" {
		_ = tmuxCmd("kill-window", "-t", c.target()).Run()
	}
}

// contractorAlive reports whether a running record's window still exists; a record whose window is
// gone (a crash, a killed server) is not running any more.
var contractorAlive = func(c *contractor) bool {
	if c.Window == "" {
		return false
	}
	// The id that comes back, not the exit status: tmux answers a target that no longer exists with
	// another window rather than an error.
	out, err := tmuxCmd("display-message", "-p", "-t", c.target(), "#{window_id}").Output()
	return err == nil && strings.TrimSpace(string(out)) == c.Window
}

// contractorSessionLive is whether this home's contractor session exists.
func contractorSessionLive() bool {
	return tmuxCmd("has-session", "-t", "="+contractorSession()).Run() == nil
}

// contractorSessionOurs is whether every window of session is one this home's records know. A
// window they do not know belongs to someone else, or to a start still in flight.
func contractorSessionOurs(session string, known []*contractor) bool {
	out, err := tmuxCmd("list-windows", "-t", "="+session+":", "-F", "#{window_id}").Output()
	if err != nil {
		return false
	}
	ours := map[string]bool{}
	for _, c := range known {
		if c.Window != "" && (c.Session == "" || c.Session == session) {
			ours[c.Window] = true
		}
	}
	for _, w := range strings.Fields(string(out)) {
		if !ours[w] {
			return false
		}
	}
	return true
}

// killContractorSession ends the session once nothing runs in it, so it never keeps the server
// alive after the person's last window closes. Only a session that is wholly this home's.
var killContractorSession = func(running int) {
	session := contractorSession()
	if running == 0 && contractorSessionLive() && contractorSessionOurs(session, loadContractors()) {
		_ = tmuxCmd("kill-session", "-t", "="+session).Run()
	}
}
