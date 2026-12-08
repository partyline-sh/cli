package main

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// The task box at the bottom of Sessions: d puts the cursor in it, a task is typed, and ⏎ starts
// a new session on it in the folder its top line names. The session is built and started the way
// `ptln new` and the n flow do (menuDispatchStart), and the task is typed into it as its first
// message once its prompt is ready (tmux_menu_dispatch_deliver.go).
//
// While the cursor is in the box every printing key is text: no hotkey fires, as in the search
// box. The box's own keys are control keys, named on its bottom line; esc leaves it and keeps
// what was typed. A window too short for the box and every row shows one line for it, then none
// (the task is then typed where the keys are).

const (
	menuDispatchKey   = "d"
	dispatchPromptMax = 2000 // characters: the task is typed into the session as one line
)

// menuDispatch is the box's state.
type menuDispatch struct {
	focus    bool
	draft    string
	dir      string // the folder chosen with ^F; "" follows the highlighted session
	engine   string
	model    string // "" is the engine's default
	worktree bool
	busy     bool   // a start is running
	sent     string // the task that start is for; the draft is what was typed since
	at       string // the folder a task would start in now, and its branch
	branch   string
}

// dispatchRequest is one task to start a session on.
type dispatchRequest struct {
	prompt, dir, engine, model string
	worktree                   bool
}

// menuDispatchActs is what the box does. menuDispatchActions is the real set; a test stands in.
type menuDispatchActs struct {
	engine func() string           // the engine a new box starts on
	home   func() string           // the folder when no session is highlighted
	branch func(dir string) string // the branch checked out in dir, "" when it is not a repository
	// The pickers of the new-session flow. Each returns a command that ends in a dispatchPicked.
	pickFolder func(current string) tea.Cmd
	pickEngine func() tea.Cmd
	pickModel  func(engine string) tea.Cmd
	// refuse says why a task cannot be typed into engine, or "".
	refuse func(engine string) string
	// start builds, checks and opens the session and leaves the task for it; note is what to say.
	start  func(req dispatchRequest) (note string, err error)
	reload func() []tmuxMenuItem // the rows, read again once a session has been started
}

type dispatchPicked struct {
	field, value string // "folder", "engine" or "model"
	ok           bool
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

// dispatchSync keeps the folder a task would start in, and its branch, with the selection. The
// branch is read here, when the folder changes, and never while painting.
func (m menuModel) dispatchSync() menuModel {
	d := m.act.dispatch
	if d == nil {
		return m
	}
	if m.disp.engine == "" {
		m.disp.engine = d.engine()
	}
	dir := m.disp.dir
	if dir == "" && m.sessionSel >= 0 && m.sessionSel < len(m.items) && m.items[m.sessionSel].paneID != "" {
		dir = m.items[m.sessionSel].dir
	}
	if dir == "" {
		dir = d.home()
	}
	if dir != m.disp.at {
		m.disp.at, m.disp.branch = dir, d.branch(dir)
	}
	return m
}

// dispatchKey is a key pressed with the cursor in the box.
func (m menuModel) dispatchKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	d := m.act.dispatch
	switch k.String() {
	case "esc":
		m.disp.focus = false
	case "ctrl+c", "ctrl+\\":
		return m.back()
	case "enter":
		task := strings.TrimSpace(m.disp.draft)
		switch {
		case m.disp.busy:
		case task == "":
			m.note = "type a task first: a new session starts on it"
		default:
			if why := d.refuse(m.disp.engine); why != "" {
				m.note = why
				return m, nil
			}
			m.disp.busy, m.disp.sent, m.disp.draft = true, m.disp.draft, "" // what is typed from here is the next task
			req := dispatchRequest{prompt: task, dir: m.disp.at, engine: m.disp.engine, model: m.disp.model, worktree: m.disp.worktree}
			return m, func() tea.Msg {
				note, err := d.start(req)
				done := dispatchDone{note: note, err: err}
				if err == nil {
					done.items = d.reload()
				}
				return done
			}
		}
	case "backspace":
		if r := []rune(m.disp.draft); len(r) > 0 {
			m.disp.draft = string(r[:len(r)-1])
		}
	case "ctrl+u":
		m.disp.draft = ""
	case "ctrl+w":
		m.disp.worktree = !m.disp.worktree
	case "ctrl+f":
		return m, d.pickFolder(m.disp.at)
	case "ctrl+e":
		return m, d.pickEngine()
	case "ctrl+o":
		return m, d.pickModel(m.disp.engine)
	default:
		m = m.dispatchAdd(k.Text)
	}
	return m, nil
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
		if m.disp.focus {
			m = m.dispatchAdd(msg.Content)
		}
	case dispatchPicked:
		switch {
		case !msg.ok:
		case msg.field == "folder":
			m.disp.dir = msg.value
		case msg.field == "model":
			m.disp.model = msg.value
		case msg.field == "engine":
			if why := m.act.dispatch.refuse(msg.value); why != "" {
				m.note = why
			} else if msg.value != m.disp.engine {
				m.disp.engine, m.disp.model = msg.value, ""
			}
		}
		return m.dispatchSync(), tea.ClearScreen // a picker drew over the menu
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
