package main

import (
	tea "charm.land/bubbletea/v2"
	"partyline.sh/partyline/internal/brand"
)

// The boundary screens of the ctrl-\ menu: B on a session puts its folder in a boundary (a
// picker, then a confirmation that lists what happens to every open session), ⇧A makes a new
// boundary, and a boundary's row opens its screen (⏎), starts a session in it (n) or edits it
// (e). Everything they change goes through the `ptln boundary` commands' own functions
// (menuBoundActs), and every session they start or restart goes through the launch check and
// the read block like any other.

type boundScreen int

const (
	bsNone boundScreen = iota
	bsPicker
	bsForm
	bsConfirm
	bsDetail
	bsNew
	bsRestart
)

const (
	menuBoundaryKey    = "B" // on a session: put it in a boundary
	menuNewBoundaryKey = "A" // ⇧A: a new boundary; ⇧N was taken by "new AI session"
)

// menuBoundUI is the state of the boundary screens.
type menuBoundUI struct {
	screen  boundScreen
	back    boundScreen     // where esc on the form returns to
	groups  []boundaryGroup // as last read
	sess    tmuxMenuItem    // the session B was pressed on; paneID "" when none
	group   string          // the boundary in focus (boundaryGroup.key)
	sel     int             // the cursor on a screen's list
	form    boundForm
	plan    boundPlan
	start   boundStart
	restart []tmuxMenuItem // ⇧R's sessions, as its confirmation lists them
	armed   string         // the detail screen's x or d, pressed once
	busy    bool           // a declare or restart is running
	note    string         // a refusal or a result, shown where the keys are
}

// menuBoundActs is what the screens do. menuBoundActions is the real set; a test stands in.
type menuBoundActs struct {
	groups   func() []boundaryGroup
	root     func(dir string) (string, error)                                    // the folder `boundary add` would declare
	declare  func(dir string, g boundaryGroup) (string, error)                   // add <dir> --to <name>
	create   func(name string, flags map[string]string) error                    // new <name>
	edit     func(g boundaryGroup, flags map[string]string) (string, error)      // edit, and what it printed
	rmFolder func(path string) (string, error)                                   // rm <dir>
	rmGroup  func(g boundaryGroup) (string, error)                               // rm --boundary <name>
	member   func(folder string, g boundaryGroup) func(dir string) (bool, error) // boundaryJoinMember
	fresh    func() []tmuxMenuItem                                               // the rows and their state, read now
	restart  func(it tmuxMenuItem, model string) error
	close    func(it tmuxMenuItem) error
	models   func(engine string) []string          // what the engine lists on this machine
	start    func(dir, engine, model string) error // runs after the menu has closed
	reload   func() []tmuxMenuItem                 // the rows, read again after a change
}

// boundMsg is a message the boundary screens sent themselves.
type boundMsg interface{ boundMsg() }

// boundDone is the end of a change that ran off the paint path.
type boundDone struct {
	note   string
	groups []boundaryGroup
	items  []tmuxMenuItem // nil: keep the rows
}

// boundModels is what an engine listed, for the form.
type boundModels struct {
	engine string
	models []string
}

func (boundDone) boundMsg()   {}
func (boundModels) boundMsg() {}

// withBoundaries gives the menu the boundaries and their screens: rows grouped under each
// boundary, and the keys that reach them.
func (m menuModel) withBoundaries(acts *menuBoundActs) menuModel {
	m.act.bound = acts
	if acts != nil {
		m.bui.groups = acts.groups()
	}
	return m.regroup()
}

// boundHint is the list's hint for B, "" when the screens are not there.
func (m menuModel) boundHint() string {
	if m.act.bound == nil {
		return ""
	}
	return menuBoundaryKey + " boundary"
}

func (m menuModel) groupByKey(key string) (boundaryGroup, bool) {
	for _, g := range m.bui.groups {
		if g.key() == key {
			return g, true
		}
	}
	return boundaryGroup{}, false
}

// boundKey takes every key while a boundary screen is open.
func (m menuModel) boundKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.bui.busy {
		return m, nil // a change is running; its result closes the screen
	}
	m.bui.note = ""
	switch m.bui.screen {
	case bsPicker:
		return m.pickerKey(k)
	case bsForm:
		return m.formKey(k)
	case bsConfirm:
		return m.confirmKey(k)
	case bsDetail:
		return m.detailKey(k)
	case bsNew:
		return m.newKey(k)
	case bsRestart:
		return m.restartKey(k)
	}
	return m, nil
}

// boundUpdate takes the screens' own messages.
func (m menuModel) boundUpdate(msg boundMsg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case boundModels:
		if m.bui.form.offers != nil {
			m.bui.form.offers[msg.engine] = append([]string{}, msg.models...)
		}
		if m.bui.start.offers != nil {
			m.bui.start.offers[msg.engine] = append([]string{}, msg.models...)
		}
	case boundReplan:
		return m.replanned(msg), nil
	case boundDone:
		m.bui = menuBoundUI{groups: msg.groups}
		if msg.items != nil {
			m.items = msg.items
		}
		m = m.regroup()
		menuDropNamed(m.items) // a folder may have joined a boundary: the next scan says what may be named
		m.note = msg.note
		if msg.items != nil {
			return m, m.statusCmd()
		}
	}
	return m, nil
}

// closeBound leaves the screens for the list, with a note on it.
func (m menuModel) closeBound(note string) menuModel {
	m.bui = menuBoundUI{groups: m.bui.groups}
	m.note, m.armed = note, -1
	return m.regroup()
}

// shiftKey is how a key that needs shift is printed.
func shiftKey(k string) string { return brand.ShiftKey(k) }
