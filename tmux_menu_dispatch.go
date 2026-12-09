package main

import (
	"fmt"
	"maps"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// The new-task box at the bottom of Sessions and the form it opens. The box is a summary: the
// engine, model and folder a task would start on. d (or a click on the box) opens the form over
// the list (tmux_menu_dispatch_widget.go): the task is typed there, the engine, model, folder and
// worktree are chosen, and Start builds and starts the session the way `ptln new` and the n flow
// do (menuDispatchStart); the task is typed into it as its first message once its prompt is ready
// (tmux_menu_dispatch_deliver.go). Save keeps the choices for the next task and the next menu
// (tmux_menu_dispatch_store.go).
//
// While the form is open every key goes to it: no hotkey fires, as in the search box. A window
// too small to draw the form takes the task alone, on the hint line.

const (
	menuDispatchKey   = "d"
	dispatchPromptMax = 2000 // characters: the task is typed into the session as one line
)

// dispatchChoice is what a task starts on.
type dispatchChoice struct {
	engine   string
	model    string // "" is the engine's default
	dir      string // a folder chosen in the form; "" follows the highlighted session
	worktree bool   // in a new worktree, where the folder is in a git repository
}

// dispatchPlace is the folder a task would start in, read when it changes and never while painting.
type dispatchPlace struct {
	at, branch string
	repo       bool // at is in a git repository
}

// menuDispatch is the box's state. The embedded choice and place are the saved ones, which the
// box names; the form works on its own copy until Start or Save.
type menuDispatch struct {
	focus bool // the form is open
	draft string
	dispatchChoice
	dispatchPlace
	loaded bool                // the saved choice has been read
	busy   bool                // a start is running
	sent   string              // the task that start is for; the draft is what was typed since
	offers map[string][]string // the models each engine listed, once asked
	form   dispatchForm
}

// dispatchRequest is one task to start a session on.
type dispatchRequest struct {
	prompt, dir, engine, model string
	worktree                   bool
}

// menuDispatchActs is what the box does. menuDispatchActions is the real set; a test stands in.
type menuDispatchActs struct {
	engine  func() string                               // the engine a first box starts on
	engines func() []string                             // the engines the form lists
	home    func() string                               // the folder when no session is highlighted
	place   func(dir string) (branch string, repo bool) // dir's branch, and whether it is in a repository
	bound   func(dir string) *dispatchBound             // the data boundary dir is in, nil for none
	models  func(engine string) []string                // what the engine lists; asked off the paint path
	// The folder and model steps of the new-session flow. Each returns a command that ends in a
	// dispatchPicked.
	pickFolder func(current string) tea.Cmd
	pickModel  func(engine string) tea.Cmd
	// refuse says why a task cannot be typed into engine, or "".
	refuse func(engine string) string
	// start builds, checks and opens the session and leaves the task for it; note is what to say.
	start  func(req dispatchRequest) (note string, err error)
	reload func() []tmuxMenuItem // the rows, read again once a session has been started
	load   func() dispatchChoice // the choice kept from the last menu
	save   func(dispatchChoice) error
}

type dispatchPicked struct {
	field, value string // "folder" or "model"
	ok           bool
}

// dispatchModels is what an engine listed, for the form's Model field.
type dispatchModels struct {
	engine string
	models []string
}

type dispatchDone struct {
	note  string
	err   error
	items []tmuxMenuItem
}

// dispatchShown: the box belongs to the Sessions list.
func (m menuModel) dispatchShown() bool {
	return m.act.dispatch != nil && m.tab == 0 && m.bui.screen == bsNone && !m.renaming
}

// dispatchSync keeps the folder a task would start in, and its branch, with the selection, for
// the box and for the open form. Both are read here, when the folder changes.
func (m menuModel) dispatchSync() menuModel {
	d := m.act.dispatch
	if d == nil {
		return m
	}
	if !m.disp.loaded {
		m.disp.loaded, m.disp.dispatchChoice = true, d.load()
	}
	if m.disp.engine == "" || d.refuse(m.disp.engine) != "" {
		m.disp.engine, m.disp.model = d.engine(), ""
	}
	follow := ""
	if m.sessionSel >= 0 && m.sessionSel < len(m.items) && m.items[m.sessionSel].paneID != "" {
		follow = m.items[m.sessionSel].dir
	}
	if follow == "" {
		follow = d.home()
	}
	at := func(chosen string) string {
		if chosen != "" {
			return chosen
		}
		return follow
	}
	if dir := at(m.disp.dir); dir != m.disp.at {
		m.disp.at = dir
		m.disp.branch, m.disp.repo = d.place(dir)
	}
	if f := &m.disp.form; m.disp.focus && at(f.dir) != f.at {
		f.at = at(f.dir)
		f.branch, f.repo = d.place(f.at)
		f.bound = d.bound(f.at)
		m = m.widgetSnap()
	}
	return m
}

// dispatchAdd adds typed or pasted text to the task, up to dispatchPromptMax characters: the
// rest is left out and the hint line says so. A paste of any size costs no more than that.
func (m menuModel) dispatchAdd(text string) menuModel {
	room := dispatchPromptMax - len([]rune(m.disp.draft))
	add := []rune(text)
	if len(add) > room {
		add = add[:max(room, 0)]
		m.note = fmt.Sprintf("a task is limited to %d characters: the rest was left out", dispatchPromptMax)
	}
	m.disp.draft += dispatchText(string(add))
	return m
}

// dispatchText is typed or pasted text as the box keeps it: one line, no control characters.
func dispatchText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// dispatchUpdate takes the box's own messages.
func (m menuModel) dispatchUpdate(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		if m.disp.focus && m.widgetField() == wfTask {
			m = m.dispatchAdd(msg.Content)
		}
	case dispatchModels:
		offers := maps.Clone(m.disp.offers)
		if offers == nil {
			offers = map[string][]string{}
		}
		offers[msg.engine] = msg.models
		m.disp.offers = offers
		if m.disp.focus {
			m = m.widgetSnap() // a boundary's models are known only now
		}
	case dispatchPicked:
		switch {
		case !msg.ok || !m.disp.focus:
		case msg.field == "folder":
			m.disp.form.dir = msg.value // dispatchSync reads the place and its boundary
		case msg.field == "model":
			m.disp.form.model = msg.value
		}
		return m, tea.ClearScreen // a picker drew over the menu
	case dispatchDone:
		sent := m.disp.sent
		m.disp.busy, m.disp.sent = false, ""
		if msg.err != nil {
			// The task comes back to the box, in front of anything typed since.
			m.disp.draft = strings.TrimSpace(sent + " " + m.disp.draft)
			m.note = "not started: " + firstLineOf(msg.err.Error())
			return m, tea.ClearScreen
		}
		m.note = "✓ " + msg.note
		if msg.items != nil {
			m = m.swapItems(msg.items)
		}
		// The start may have written to the terminal (a worktree's progress line).
		return m, tea.Batch(m.statusCmd(), tea.ClearScreen)
	}
	return m, nil
}
