//go:build darwin && tray

// BUILD TAG, not just `darwin`: this package needs cgo (systray binds Cocoa), and the release gate
// runs `go vet ./...` + `go test ./...` before goreleaser. With CGO_ENABLED=0 — which is how the CLI
// is built — those commands FAIL to compile systray and would break the release for a binary the
// pipeline doesn't even ship. Requiring an explicit tag keeps the tray out of every `./...` walk.
//
//	build it with:  CGO_ENABLED=1 go build -tags tray ./cmd/ptln-tray

// Command ptln-tray is the O.13 companion: ONE macOS menu bar icon showing what this machine is
// doing, with the controls to change it.
//
// THE GUARDRAIL (Epic O, slice O.13): the tray shows STATE and offers CONTROL. It never
// renders CONTENT. "2 agents waiting on you" and "claude · partyline · waiting" are state; the
// transcript, the diff, the todos, the review are content and belong in the web app. If you're about
// to add a scrollback pane, stop and add a deep link instead — that line is what keeps this a
// launcher rather than a second, worse client.
//
// ONE TRAY PER CONTROL PLANE. `ptln llms` wakes this process rather than owning its own icon, and a
// file lock makes a second launch exit silently. What the menu contains varies with what's running;
// the icon does not multiply.
//
// The lock is scoped to api.ConfigDir, so production and a staging endpoint each get exactly one
// icon rather than fighting over a single machine-global one. That was the bug: a staging daemon
// started, its tray hit production's lock, and it exited — so the environment you were actually
// working in was the one you could never see.
//
// It reimplements NOTHING: one `ptln state` call gives account + daemon + live sessions, and every
// action shells the CLI.
package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"fyne.io/systray"

	"partyline.sh/partyline/internal/api"
	"partyline.sh/partyline/internal/traymenu"
)

//go:embed icon.png
var iconPNG []byte

const (
	defaultWebBase = "https://partyline.sh"
)

// webBase is the web app the menu links open. It follows whatever control plane `ptln state`
// reports, because a tray that SAYS staging while "Open board" opens production is worse than no
// label at all. Written by the refresh loop and read by menu-click goroutines, so it is atomic
// rather than a plain string.
var webBase atomic.Value // string; seeded to production, so an older `ptln` behaves exactly as before

func init() { webBase.Store(defaultWebBase) }

// ---- state (mirrors `ptln state`; unknown fields ignored so a newer CLI never breaks an older tray)

// machine mirrors `ptln state`; the menu is built from it in internal/traymenu, where it is tested
// without a menu bar.
type machine = traymenu.State

type session = traymenu.Session

type readFail int

const (
	readOK     readFail = iota
	readNoCLI           // `ptln` isn't on PATH at all
	readTooOld          // present, but predates `ptln state`
)

// readState shells the CLI for the machine snapshot. The two failure modes stay DISTINCT because
// they need different advice: reporting an old CLI as "not found" sends you hunting for a binary
// that's sitting right there.
func readState() (machine, readFail) {
	return parseState(exec.Command(ptlnBin(), "state").Output())
}

// statePath is the snapshot the background watcher writes (state_snapshot.go in the CLI).
func statePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".partyline", "state.json")
}

// readStateFile reads the watcher's snapshot.
func readStateFile() (machine, readFail) { return parseState(os.ReadFile(statePath())) }

func parseState(out []byte, err error) (machine, readFail) {
	if err != nil {
		if _, lookErr := exec.LookPath(ptlnBin()); lookErr != nil {
			return machine{}, readNoCLI
		}
		return machine{}, readTooOld
	}
	var m machine
	if err := json.Unmarshal(out, &m); err != nil {
		return machine{}, readTooOld
	}
	return m, readOK
}

// trayTitle renders the header row: "Partyline vX.Y.Z", or a dev build as it is.
func trayTitle(version string) string { return traymenu.Title(version) }

// ptlnBin resolves WHICH ptln to shell out to. The tray renders nothing of its own — version, env,
// sessions, the web base behind Open board / Open fleet all come from `ptln state` — so running the
// wrong binary means the whole menu describes the wrong control plane.
//
// It used to be a bare "ptln" from PATH. On a machine with production installed via Homebrew, a
// STAGING tray therefore reported production's version and production's URLs while claiming to be
// staging: PATH does not care which daemon started us.
//
// PTLN_BIN is set by whichever ptln spawned this tray (wakeTray) and baked into the LaunchAgent, so
// the tray follows its launcher. Falling back to PATH keeps a hand-started tray working.
func ptlnBin() string {
	if v := strings.TrimSpace(os.Getenv("PTLN_BIN")); v != "" {
		if fi, err := os.Stat(v); err == nil && !fi.IsDir() {
			return v
		}
	}
	return "ptln"
}

// termRun opens a Terminal window running a command. Used ONLY for sign-in, which genuinely has
// nowhere else to happen and has no existing window to steal focus from. Session rows deliberately
// do NOT use this — see the note where the rows are built.
func termRun(cmd string) {
	if testing.Testing() { // a test never opens a window on the machine it runs on
		return
	}
	_ = exec.Command("osascript", "-e",
		fmt.Sprintf("tell application \"Terminal\" to do script %q\ntell application \"Terminal\" to activate", cmd)).Run()
}

// quietPath marks "no desktop notifications". The tray BADGE is the always-on signal; the banner is
// the interrupting one, so it's the one that gets a switch. Toggled from the menu, persisted here so
// it survives a restart.
func quietPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".partyline", "tray-quiet")
}

func quiet() bool { _, err := os.Stat(quietPath()); return err == nil }

func setQuiet(on bool) {
	p := quietPath()
	if on {
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		_ = os.WriteFile(p, []byte("quiet\n"), 0o600)
		return
	}
	_ = os.Remove(p)
}

// notify posts a macOS notification for exactly ONE thing — the waiting count RISING — because
// that's the state that costs real wall-clock while you're looking elsewhere.
//
// It is deliberately INERT: no link, no action, nothing that opens or launches. A notification that
// starts something is a trap here, because the session you'd be "opening" is already running in a
// terminal somewhere — acting on it spawns a SECOND client against the same session rather than
// taking you to the first. So the banner says where to look and gets out of the way.
func notify(body string) {
	if quiet() {
		return
	}
	nativeNotify(body)
}

// lockSingleInstance holds an exclusive flock for this process's lifetime. `ptln llms` wakes the
// tray and a LaunchAgent may already run one — without this you'd collect a menu bar full of
// identical icons. flock rather than a pidfile because the kernel releases it when the process dies,
// so a crash can never leave a stale lock that blocks the tray forever.
// trayLockFile holds the flock'd file for the WHOLE process lifetime. It MUST be a package var, not a
// local: an *os.File that falls out of scope is garbage-collected, and os.File's finalizer calls
// Close() on the fd — which RELEASES the flock. That was the bug behind the menu-bar phone pileup: the
// first tray grabbed the lock, GC then quietly dropped it, and every later wakeTray spawn acquired it
// again → N icons. Keeping the reference alive here is what makes the singleton actually hold.
var trayLockFile *os.File

func lockSingleInstance() bool {
	// PER CONTROL PLANE. The lock used to live at ~/.partyline/tray.lock — machine-global — so a
	// staging tray exited silently the moment a production one was running, and you could never see
	// the environment you were actually working in. api.ConfigDir keeps production at ~/.partyline
	// exactly as before; every other endpoint gets its own directory, and its own icon.
	dir := api.ConfigDir()
	_ = os.MkdirAll(dir, 0o700)
	f, err := os.OpenFile(filepath.Join(dir, "tray.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true // can't lock → assume we're alone rather than refusing to start
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return false // another tray holds it
	}
	trayLockFile = f // hold the reference (and thus the fd + flock) for the process lifetime
	// Our pid, for `ptln tray off`: it stops the tray holding THIS lock by pid, never every
	// ptln-tray on the machine (tray_service.go: trayLockHolder).
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return true
}

func main() {
	if !lockSingleInstance() {
		return // a tray is already showing — exit silently, never a second icon
	}
	systray.Run(onReady, func() {})
}

// slots is the menu, laid out once: systray cannot add items after start, so every row the menu
// can have exists from the beginning and is shown, hidden or retitled on each refresh.
type slots struct {
	title, update, limit, summary, moreWait *systray.MenuItem
	waiting                                 []*systray.MenuItem
	all                                     *systray.MenuItem
	allRows                                 []*systray.MenuItem
	loops                                   *systray.MenuItem
	allowances                              []*systray.MenuItem
	boundaries, phone, web                  *systray.MenuItem
	open, notify, quit                      *systray.MenuItem
}

const maxAllowances = 4

func info(title string) *systray.MenuItem {
	m := systray.AddMenuItem(title, "")
	m.Disable()
	m.Hide()
	return m
}

func layout() *slots {
	s := &slots{title: info("Partyline"), update: info(""), limit: info("")}
	s.title.Show()
	systray.AddSeparator()
	s.summary = info("")
	s.summary.Show()
	for i := 0; i < traymenu.MaxWaiting; i++ {
		s.waiting = append(s.waiting, systray.AddMenuItem("", "switch Partyline to this session"))
		s.waiting[i].Hide()
	}
	s.moreWait = info("")
	s.all = systray.AddMenuItem("All sessions", "every session open in Partyline")
	s.all.Hide()
	for i := 0; i < traymenu.MaxAll; i++ {
		r := s.all.AddSubMenuItem("", "")
		r.Hide()
		s.allRows = append(s.allRows, r)
	}
	systray.AddSeparator()
	s.loops = systray.AddMenuItem("", "the Loops board on the web page")
	s.loops.Hide()
	for i := 0; i < maxAllowances; i++ {
		s.allowances = append(s.allowances, info(""))
	}
	s.boundaries = systray.AddMenuItem("", "data boundaries, in the session manager")
	s.boundaries.Hide()
	s.phone = info("")
	s.web = systray.AddMenuItem("Open web page", "usage and the Loops board in your browser")
	systray.AddSeparator()
	s.open = systray.AddMenuItem("Open session manager", "ptln, in a terminal")
	s.notify = systray.AddMenuItem("Desktop notifications", "banner when an agent starts waiting on you")
	systray.AddSeparator()
	s.quit = systray.AddMenuItem("Quit tray", "closes the icon; your sessions keep running")
	return s
}

// set shows a row with title, or hides it when title is "".
func set(m *systray.MenuItem, title string, enabled bool) {
	if title == "" {
		m.Hide()
		return
	}
	m.SetTitle(title)
	if enabled {
		m.Enable()
	} else {
		m.Disable()
	}
	m.Show()
}

// fill puts the built menu into the slots, and returns each acting row's action.
func (s *slots) fill(m traymenu.Menu) map[*systray.MenuItem]string {
	acts := map[*systray.MenuItem]string{}
	row := func(item *systray.MenuItem, r traymenu.Row) {
		set(item, r.Title, r.Action != "")
		if r.Action != "" {
			acts[item] = r.Action
		}
	}
	set(s.title, m.Title, false)
	set(s.update, m.Update, false)
	set(s.limit, m.Limit, false)
	set(s.summary, m.Summary, false)
	for i, item := range s.waiting {
		r := traymenu.Row{}
		if i < len(m.Waiting) {
			r = m.Waiting[i]
		}
		row(item, r)
	}
	set(s.moreWait, m.MoreWait, false)
	if m.AllTitle == "" {
		s.all.Hide()
	} else {
		s.all.SetTitle(m.AllTitle)
		s.all.Show()
	}
	for i, item := range s.allRows {
		r := traymenu.Row{}
		if i < len(m.All) {
			r = m.All[i]
		}
		row(item, r)
	}
	row(s.loops, m.Loops)
	for i, item := range s.allowances {
		t := ""
		if i < len(m.Allowances) {
			t = m.Allowances[i]
		}
		set(item, t, false)
	}
	row(s.boundaries, m.Boundaries)
	set(s.phone, m.Phone, false)
	row(s.web, m.Web)
	return acts
}

// act does what a row says: switch Partyline to a session, open the web page, or open the manager.
// Each runs the CLI; nothing here is done twice for one click.
func act(action string) {
	switch {
	case strings.HasPrefix(action, traymenu.ActFocus+":"):
		out, err := exec.Command(ptlnBin(), "_tray-focus", strings.TrimPrefix(action, traymenu.ActFocus+":")).Output()
		// No terminal shows Partyline: open the session manager, which attaches on that session.
		if err != nil || strings.TrimSpace(string(out)) != "shown" {
			termRun(ptlnBin())
		}
	case action == traymenu.ActWeb:
		_ = exec.Command(ptlnBin(), "web").Start()
	case action == traymenu.ActBoard:
		_ = exec.Command(ptlnBin(), "web", "--board").Start()
	case action == traymenu.ActManager:
		termRun(ptlnBin())
	}
}

func onReady() {
	systray.SetTemplateIcon(iconPNG, iconPNG)
	s := layout()
	clicks := make(chan *systray.MenuItem, 8)
	forward := func(m *systray.MenuItem) {
		go func() {
			for range m.ClickedCh {
				clicks <- m
			}
		}()
	}
	for _, m := range append(append(append([]*systray.MenuItem{}, s.waiting...), s.allRows...), s.loops, s.boundaries, s.web) {
		forward(m)
	}
	var acts atomic.Value // map[*systray.MenuItem]string
	acts.Store(map[*systray.MenuItem]string{})

	lastWaiting := -1 // -1 = first pass, so we never announce pre-existing waits
	show := func(m machine, fail readFail) {
		menu := traymenu.Build(m, time.Now())
		switch fail {
		case readNoCLI:
			menu.Title = "Partyline — ptln not installed"
		case readTooOld:
			menu.Title = "Partyline — ptln too old, run: ptln upgrade"
		}
		acts.Store(s.fill(menu))
		systray.SetTitle(menu.Badge) // the one number worth a glance: sessions blocked on you
		if lastWaiting >= 0 && m.Waiting > lastWaiting {
			if m.Waiting == 1 {
				if w := firstWaiting(m.Sessions); w != nil {
					notify(fmt.Sprintf("%s · %s is waiting on you", w.Tool, w.Dir))
				} else {
					notify("1 agent is waiting on you")
				}
			} else {
				notify(fmt.Sprintf("%d agents are waiting on you", m.Waiting))
			}
		}
		lastWaiting = m.Waiting
		systray.SetTooltip(menu.Tooltip)
	}
	checkNotify := func() {
		if quiet() {
			s.notify.Uncheck()
		} else {
			s.notify.Check()
		}
	}
	checkNotify()
	// The state, on a goroutine of its own: a slow `ptln state` never holds a click. The watcher's
	// snapshot is read when it changes; without one, `ptln state` runs at most every CLIEvery.
	go func() {
		var poll traymenu.Poller
		for {
			info, err := os.Stat(statePath())
			var mtime time.Time
			if err == nil {
				mtime = info.ModTime()
			}
			switch poll.Next(time.Now(), mtime, err == nil) {
			case traymenu.ReadFile:
				show(readStateFile())
			case traymenu.RunCLI:
				show(readState())
			}
			time.Sleep(traymenu.CheckEvery)
		}
	}()
	go func() {
		for {
			select {
			case m := <-clicks:
				if a := acts.Load().(map[*systray.MenuItem]string)[m]; a != "" {
					go act(a)
				}
			case <-s.open.ClickedCh:
				termRun(ptlnBin())
			case <-s.notify.ClickedCh:
				setQuiet(!quiet()) // badge stays either way; this only silences the banner
				checkNotify()
			case <-s.quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

func firstWaiting(ss []session) *session {
	for i := range ss {
		if ss[i].Status == "waiting" {
			return &ss[i]
		}
	}
	return nil
}
