package main

import (
	"os"

	tea "charm.land/bubbletea/v2"
	"slices"
	"strings"
)

// The one window: the ctrl-\ menu, All sessions, Jobs, Loops, Usage and Boundaries. Each is its own program in its
// own popup, and a popup cannot open a popup (see tmuxSessionPopup), so a switch is a request the
// program leaves on its way out. The process that opened the popup (runScreens) opens the screen
// asked for once display-popup has returned.

type screenID string

const (
	screenSessions screenID = "S"
	screenAll      screenID = "O"
	screenJobs     screenID = "J"
	screenLoops    screenID = "L"
	screenUsage    screenID = "U"
	// Boundaries is the ctrl-\ menu's program opened on its Boundaries screen
	// (tmux_menu_bound_home.go): B is "put in a boundary" on Sessions, so its key is D. D was the
	// docs on All sessions (now w) and a job's delete on Jobs (now x).
	screenBoundaries screenID = "D"
)

// screenOrder is the screens as the tab strip lists them; a screen's id is its switch key.
var screenOrder = []screenID{screenSessions, screenAll, screenJobs, screenLoops, screenUsage, screenBoundaries}

var screenNames = map[screenID]string{screenSessions: "Sessions", screenAll: "All sessions", screenJobs: "Jobs", screenLoops: "Loops", screenUsage: "Usage", screenBoundaries: "Boundaries"}

// screenSwitchEnv names the file a screen leaves its request in. It is set on the popup by
// runScreens; a screen run any other way (`ptln loop tab` in a terminal) has nobody to ask.
const screenSwitchEnv = "PARTYLINE_SCREEN_SWITCH"

// screenChrome is what the four screens share. A screen's model holds one.
type screenChrome struct {
	solo bool     // run outside the one window: the switch keys do nothing
	to   screenID // the screen a switch key asked for; the program quits with it set
	// Read by load (screen_chrome.go): the accounts' limits, and what needs the person on the
	// other screens. A screen with no entry shows no count.
	limits menuQuota
	counts map[screenID]int
	reads  bool // a program is showing the screen: load reads the machine. Not a fixture's.
	// path is the request file this program was given, "" when it runs on its own.
	path string
}

// screenChromeHere is the chrome of a screen in the program that shows it.
func screenChromeHere() screenChrome {
	path := screenSwitchPath()
	// Taken out of the environment once read. A screen starts long-lived processes (Jobs' "run
	// now" supervisor, Loops' watcher and its builders) that inherit this program's environment;
	// with the variable still set, any screen opened under one of them thought it was part of a
	// window that closed long ago.
	os.Unsetenv(screenSwitchEnv)
	return screenChrome{solo: path == "", reads: true, path: path}
}

// screenSwitchPath is the request file, "" for a screen nobody opened as part of the window. The
// name is spelled out here because the environment reference is generated from os.Getenv calls.
func screenSwitchPath() string { return strings.TrimSpace(os.Getenv("PARTYLINE_SCREEN_SWITCH")) }

// switchKey takes a key pressed on screen `on` while no text input has focus: the caller must not
// offer it a key that a search box, a rename field or a form is taking. taken says the key was a
// switch key; quit that it asked for another screen, so the program exits with c.to set. The key
// of the screen already showing is taken and does nothing.
func (c *screenChrome) switchKey(on screenID, key string) (quit, taken bool) {
	to := screenID(key)
	if c.solo || !slices.Contains(screenOrder, to) {
		return false, false
	}
	if to == on {
		return false, true
	}
	c.to = to
	return true, true
}

// screenWebOpen opens the web page in the browser (webPageStart); a variable so tests stand in.
var screenWebOpen = func() error { return webPageStart() }

// webKey takes ⇧W, the web page, beside the switch keys and under the same condition: no text
// input has focus. It is not a screen: the page opens in the browser and the screen stays. It
// works outside the window too, since ptln web needs no tmux. Sessions takes ⇧W as its Commands
// entry instead (tmuxCommandItems), which closes the menu as every entry there does.
func (c screenChrome) webKey(key string) (tea.Cmd, bool) {
	if key != menuWebPageKey {
		return nil, false
	}
	return func() tea.Msg {
		_ = screenWebOpen() // as the menu's entry: its output goes nowhere
		return nil
	}, true
}

// leave writes the request for runScreens, once the program has exited.
func (c screenChrome) leave() error {
	if c.to == "" || c.path == "" {
		return nil
	}
	return os.WriteFile(c.path, []byte(c.to), 0o600)
}

// screenPopup is a screen's display-popup command on a client of cols x rows.
func screenPopup(screen screenID, self string, cols, rows int, args ...string) []string {
	switch screen {
	case screenSessions:
		return menuPopupCommand(self, cols, rows)
	case screenAll:
		return launcherPopupCommand(self, cols, rows)
	case screenJobs:
		return jobsPopupCommand(self, cols, rows)
	case screenUsage:
		return usagePopupCommand(self, cols, rows)
	case screenBoundaries:
		return append(menuPopupCommand(self, cols, rows), menuBoundariesArg)
	}
	return loopsPopupCommand(self, cols, rows, args...)
}

// popupWithEnv adds environment for the program a display-popup command runs.
func popupWithEnv(args []string, env ...string) []string {
	out := []string{args[0]}
	for _, e := range env {
		out = append(out, "-e", e)
	}
	return append(out, args[1:]...)
}

// runScreens opens first, then each screen the one before it asked for, until one closes without
// asking. args go to the first screen only: they say how it was asked for (a contractor to select).
func runScreens(first screenID, args ...string) error {
	request, err := os.CreateTemp("", "ptln-screen-switch-*")
	if err != nil {
		return err
	}
	request.Close()
	defer os.Remove(request.Name())
	action, err := os.CreateTemp("", "ptln-loops-action-*")
	if err != nil {
		return err
	}
	action.Close()
	defer os.Remove(action.Name())
	for screen := first; screen != ""; {
		for _, path := range []string{request.Name(), action.Name()} {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				return err
			}
		}
		cols, rows := tmuxClientSize()
		env := []string{screenSwitchEnv + "=" + request.Name()}
		if screen == screenLoops {
			env = append(env, "PARTYLINE_LOOPS_ACTION="+action.Name())
		}
		popup := popupWithEnv(screenPopup(screen, selfExe(), cols, rows, args...), env...)
		if err := tmuxCmd(popup...).Run(); err != nil {
			return err
		}
		// Search-on-open and the contractor to select belong to how the window was asked for,
		// not to a screen switched back to.
		args, launcherSearch = nil, false
		b, err := os.ReadFile(request.Name())
		if err != nil {
			return err
		}
		if next := screenID(strings.TrimSpace(string(b))); slices.Contains(screenOrder, next) {
			screen = next
			continue
		}
		if screen == screenLoops {
			return loopsAfterPopup(action.Name())
		}
		screen = ""
	}
	return nil
}
