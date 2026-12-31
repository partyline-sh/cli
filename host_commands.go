package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The programs partyline runs that reach past its own processes on the machine: open and
// xdg-open (a browser, an app), osascript (Terminal, iTerm), and launchctl, systemctl and pkill,
// which act on the person's login session whatever HOME says. Every run of one goes through
// hostCommand, the one guard, and TestHostProgramsGoThroughTheGuard fails on one that does not.
//
//   - launchctl, systemctl and pkill run only when realSession allows it (session_guard.go):
//     HOME is the login home, and never under `go test`, unless the test stands realSession in;
//   - under a test, any of them runs only when PATH finds it in a temporary directory, a stand-in
//     the test put there; the machine's real program is not run.
//
// A refused command comes back with Err set, so its Run, Output or Start returns the reason and
// runs nothing.

// sessionPrograms act on the login session (launchd's gui domain, systemd's --user manager, its
// processes).
var sessionPrograms = []string{"launchctl", "systemctl", "pkill"}

func hostCommand(name string, args ...string) *exec.Cmd {
	return hostCommandContext(context.Background(), name, args...)
}

func hostCommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	if slices.Contains(sessionPrograms, filepath.Base(name)) {
		if err := realSession(); err != nil {
			cmd.Err = err
			return cmd
		}
	}
	if testing.Testing() && !standIn(name) {
		cmd.Err = errors.New(name + " is not run from a test: put a stand-in for it on PATH in a temporary directory")
	}
	return cmd
}

// standIn: PATH finds name in a temporary directory.
func standIn(name string) bool {
	path, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	return err == nil && strings.HasPrefix(resolved, tmp+string(filepath.Separator))
}
