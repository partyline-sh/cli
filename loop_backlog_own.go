package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A session of the queue's own. An item is bound to the session that added it, and a loop needs a
// live session behind it; when that session has closed, the automatic start stops. A repository
// can be set to have Partyline open a session for the item instead
// (`ptln loop backlog auto on --own-session [<engine>]`, off unless turned on): a new tab in the
// item's checkout, opened without taking focus, into which one line is typed once its prompt is
// idle and empty: the instruction to run `ptln loop backlog start <id>`. That is all that is
// typed. The item's title and text are never typed or sent anywhere, and an idea never gets a
// session: starting an idea prints its text, and nobody started that model.

// backlogCauseNoSession is the stored cause of a start refused for want of a session
// (backlogSessionProblem). With the setting on, an item held for this cause is eligible again;
// an item held for any other reason stays held.
const backlogCauseNoSession = "no-session"

// backlogOwnEngines are the engines a session can be opened on: the handoff types only into a
// pane that is idle with an empty prompt, and paneIdleEmpty knows these two engines' prompts.
var backlogOwnEngines = []string{"claude", "codex"}

// backlogHandoffWait is how long the opened session has to show an idle, empty prompt, and then to
// start the item it was asked to start.
const backlogHandoffWait = 2 * time.Minute

// backlogOpened is the session the queue opened for an item.
type backlogOpened struct {
	Pane   string    `json:"pane"`
	Key    string    `json:"key,omitempty"`
	Tab    string    `json:"tab"`
	Engine string    `json:"engine"`
	At     time.Time `json:"at"`
	Typed  time.Time `json:"typed,omitzero"` // when the one line was typed
	// What makes the pane this session and no other: Key is a secret set on the pane itself when
	// it was opened, and PID and Started are the pane's process. A pane id alone is not identity:
	// after a tmux server restart the same %N is another session.
	PID     int    `json:"pid,omitempty"`
	Started string `json:"started,omitempty"`
	// Opening: recorded before the tab is opened, so a tab that cannot be recorded is never opened.
	Opening bool `json:"opening,omitempty"`
}

// backlogPaneOption is the pane option that holds an opened session's secret.
const backlogPaneOption = "@ptln_backlog"

// The seams the tests stand in for: opening and closing the tab, whether a pane is the session
// that was opened, whether its prompt is ready for the line, and typing it.
var (
	backlogOpenSession = backlogOpenTab
	backlogCloseTab    = func(pane string) { _ = tmuxCmd("kill-pane", "-t", pane).Run() }
	backlogPaneOurs    = backlogPaneIs
	backlogPaneReady   = func(pane string) bool {
		idle, _ := paneIdleEmpty(pane)
		return idle && !paneWatched(pane)
	}
	backlogWake = wakePane
)

// backlogPaneIs reports whether the pane is the session the queue opened: the secret is read from
// the pane's own options (show-options -p reads the pane and nothing it inherits from), and the
// pane's process is the one that was running when the tab was opened.
func backlogPaneIs(o backlogOpened) bool {
	if o.Pane == "" || o.Key == "" || o.PID <= 0 || o.Started == "" {
		return false
	}
	key, err := tmuxCmd("show-options", "-p", "-v", "-t", o.Pane, backlogPaneOption).Output()
	if err != nil || strings.TrimSpace(string(key)) != o.Key {
		return false
	}
	pid, err := tmuxCmd("display-message", "-p", "-t", o.Pane, "#{pane_pid}").Output()
	return err == nil && strings.TrimSpace(string(pid)) == strconv.Itoa(o.PID) && processStarted(o.PID) == o.Started
}

// backlogOpenTab opens a session of engine in dir as a new tab of the person's Partyline window,
// without taking focus: the session `ptln new` would build (newSessionSpec), created the way a
// restored session is (tmuxMerge: new-window -d). Nothing is selected and nothing attaches. The
// pane is given key as its own secret, and its process is recorded with it.
func backlogOpenTab(engine, dir, title, key string) (opened backlogOpened, err error) {
	if tmuxCmd("has-session", "-t", tmuxSessionName).Run() != nil {
		return opened, fmt.Errorf("Partyline has no window open to put a session in")
	}
	spec, err := newSessionSpec(engine, dir, "", "", "", false, false, 0)
	if err != nil {
		return opened, err
	}
	spec.Label = title
	// The session is opened only to start a loop, and a loop is not started in a data boundary:
	// that is asked first, so no tab is opened for a start that would be refused. Then the
	// session itself is asked like every session launch, which puts it on the boundary's default
	// model; tmuxMerge asks again and gives it the read block.
	if err := boundaryAllowsLaunch(&Spec{Run: "loop", Label: "a session for the backlog's loop", Dir: dir}); err != nil {
		return opened, err
	}
	if err := boundaryAllowsLaunch(&spec); err != nil {
		return opened, err
	}
	pane, err := tmuxMerge([]Spec{spec})
	if err != nil {
		return opened, err
	}
	opened.Pane = pane
	if err := tmuxCmd("set-option", "-p", "-t", pane, backlogPaneOption, key).Run(); err != nil {
		return opened, fmt.Errorf("its tab could not be marked: %v", err)
	}
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if opened.PID, _ = strconv.Atoi(strings.TrimSpace(string(out))); err != nil || opened.PID <= 0 {
		return opened, fmt.Errorf("its tab's process could not be read")
	}
	if opened.Started = processStarted(opened.PID); opened.Started == "" {
		return opened, fmt.Errorf("its tab's process is gone")
	}
	return opened, nil
}

// backlogHandoffLine is the one line typed into the opened session. It names the item by id only.
func backlogHandoffLine(id string) string {
	return fmt.Sprintf("Run `ptln loop backlog start %s` and then follow what it prints.", id)
}

// ownEngine is the repository's own-session setting: whether it is on, and the engine it names.
func (b *backlog) ownEngine(repo string) (engine string, on bool) {
	engine, on = b.Own[repo]
	return engine, on
}

// wantsOwnSession: the setting is on for the item's repository and no usable session is bound to it.
func (b *backlog) wantsOwnSession(it backlogItem) bool {
	_, on := b.ownEngine(it.Repo)
	return on && it.Kind != backlogIdea && backlogSessionProblem(it) != ""
}

// backlogLaunchEngine is the engine a session for the item is opened on: the one the setting
// names, else the engine of the session that added it. hold is why none can be.
func backlogLaunchEngine(it backlogItem, named string) (engine, hold string) {
	engine = named
	if engine == "" && it.Session != nil {
		engine = it.Session.Engine
	}
	switch {
	case engine == "":
		return "", "no session is bound to it and no engine is named: name an engine with `ptln loop backlog auto on --own-session <engine>`"
	case !slices.Contains(backlogOwnEngines, engine):
		return "", fmt.Sprintf("a session cannot be opened on %s (only claude and codex): name one with `ptln loop backlog auto on --own-session <engine>`", termSafe(engine))
	}
	return engine, ""
}

// backlogOwnHold is backlogAutoHold for an item the queue will open a session for: every stop
// condition, with the allowance checked for the account about to be launched.
func (b *backlog) ownHold(top backlogItem, now time.Time) (hold, note string) {
	if o := top.Opened; o != nil {
		return fmt.Sprintf("opened a session for this item (tab %s)", termSafe(o.Tab)), ""
	}
	for _, other := range b.Items { // one session at a time in a repository
		if other.Repo == top.Repo && other.ID != top.ID && other.Opened != nil && other.Reason == "" {
			return fmt.Sprintf("waiting for the session opened for %s", termSafe(other.ID)), ""
		}
	}
	named, _ := b.ownEngine(top.Repo)
	engine, why := backlogLaunchEngine(top, named)
	if why != "" {
		return why, ""
	}
	if top.Checkout == "" {
		return "it records no checkout to open a session in; " + backlogBindAdvice(top), ""
	}
	return backlogAutoHoldFor(top, &limitAccount{engine, configHome(engine)}, now)
}

// openOwnSession opens the item's session and records it on the item; the caller holds the lock.
// The item is marked as opening, and that is written, before anything is opened: a backlog that
// cannot be written opens no tab, where it would otherwise open one on every tick. A tab that
// cannot be opened is the item's failed start, with the command to start it by hand; one that
// cannot be recorded once open is closed again.
func (b *backlog) openOwnSession(id string, now time.Time) error {
	it := b.find(id)
	named, _ := b.ownEngine(it.Repo)
	engine, why := backlogLaunchEngine(*it, named)
	if why != "" {
		it.Held = why
		return nil
	}
	if !loopIDPattern.MatchString(it.ID) {
		return nil // its id is what gets typed: nothing but a generated id is (loadBacklog says so on its card)
	}
	key, err := localPageSecret() // 32 random bytes, as hex
	if err != nil {
		return err
	}
	tab := tmuxWindowName(it.Title)
	it.Reason, it.Cause = "", "" // held for want of a session until now, if it was
	it.Opened = &backlogOpened{Opening: true, Key: key, Tab: tab, Engine: engine, At: now.UTC()}
	if err := b.save(); err != nil {
		return err
	}
	opened, err := backlogOpenSession(engine, it.Checkout, tab, key)
	if err != nil {
		if opened.Pane != "" {
			backlogCloseTab(opened.Pane)
		}
		it.Opened = nil
		it.Reason = fmt.Sprintf("could not open a session for it (%v); %s", err, backlogBindAdvice(*it))
		return nil
	}
	it.Opened.Opening, it.Opened.Pane, it.Opened.PID, it.Opened.Started = false, opened.Pane, opened.PID, opened.Started
	it.Held, it.Note = fmt.Sprintf("opened a session for this item (tab %s)", termSafe(tab)), ""
	if err := b.save(); err != nil {
		backlogCloseTab(opened.Pane) // not recorded: it must not stay open, to be opened again
		return err
	}
	return nil
}

// pinned: a session is open for the item and has not failed, or its loop is being started. Such
// an item does not move, and nothing moves ahead of it.
func (it backlogItem) pinned() bool {
	return it.Opened != nil && it.Reason == "" || it.Status == backlogStarting
}
