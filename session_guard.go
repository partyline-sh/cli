package main

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"testing"
)

// The person's login session is one per user: launchd's gui/<uid> domain, systemd's --user
// manager, and the processes they run. A command run with another HOME (a scratch home, a test, a
// reviewer's sandbox) still reaches that session, so `launchctl bootout gui/<uid>/…` or a pkill
// from it took down the person's real tray. realSession says whether this process may act on the
// session: only when HOME is the login home the user database names, and never under `go test`.
// Every launchctl, systemctl and pkill runs through hostCommand (host_commands.go), which asks it
// first; it also guards what does more than run one of them:
//
//   - tray_service.go: trayOn, trayOff (the plist, and the tray process it stops) and the refresh;
//     trayLaunchctl (bootout, bootstrap, print, kickstart) through hostCommand;
//   - tray_wake.go: wakeTrayNow and the stray-tray reap;
//   - remote_relay_service.go: runRelayServiceCommands and status (the private gateway's launchd or
//     systemd unit) through hostCommand.
//
// Not covered, because they signal only processes this process started (by pid or process
// group): contractor.go, proctree.go, jobs_runner.go, card_viewer.go, desktop_connect.go and
// internal/phoneterm. The watcher restarts by exec'ing itself, with no signal to anyone.
var realSession = func() error {
	if testing.Testing() {
		return errors.New("the login session is not touched from tests")
	}
	login, err := loginHome()
	if err != nil {
		return fmt.Errorf("cannot tell whether HOME is your login home, so your login session is left alone: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return sessionHomeCheck(home, login)
}

// loginHome is this uid's home in the user database. user.Current is not used: built without cgo
// on Linux it falls back to $HOME for a user missing from /etc/passwd, which is the very value
// being checked. LookupId does not fall back; when it cannot answer, the session is left alone.
func loginHome() (string, error) {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return "", err
	}
	if u.HomeDir == "" {
		return "", errors.New("no home directory in the user database")
	}
	return u.HomeDir, nil
}

// sessionHomeCheck: HOME is the login home.
func sessionHomeCheck(home, login string) error {
	if !sameDir(home, login) {
		return fmt.Errorf("HOME is %s, not your login home %s: refusing to change your login session's services or processes from another home", home, login)
	}
	return nil
}
