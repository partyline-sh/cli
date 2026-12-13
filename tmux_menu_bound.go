package main

import (
	"slices"

	tea "charm.land/bubbletea/v2"
	"partyline.sh/partyline/internal/brand"
)

// The boundary screens of the ctrl-\ menu: B on a session puts its folder in a boundary (a
// picker, then a confirmation that lists what happens to every open session), ⇧A makes a new
// boundary, and a boundary's row opens its screen (⏎), starts a session in it (n) or edits it
// (e). The Boundaries screen (D, tmux_menu_bound_home.go) is the same screens with a list of
// every boundary as their home. Everything they change goes through the `ptln boundary` commands' own functions
// (boundaryActs), and every session they start or restart goes through the launch check and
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
	bsList // D: every boundary with its status, and the sessions in none
	bsMove // m: a session in no boundary to move into one
)

const (
	menuBoundaryKey    = "B" // on a session: put it in a boundary
	menuNewBoundaryKey = "A" // ⇧A: a new boundary; ⇧N was taken by "new AI session"
)

// menuBoundUI is the state of the boundary screens.
type menuBoundUI struct {
	screen  boundScreen
	home    boundScreen     // where the screens return when done: bsNone (Sessions) or bsList (D)
	back    boundScreen     // where esc on the form, the new session or the confirmation returns to
	groups  []boundaryGroup // as last read
	sess    tmuxMenuItem    // the session B was pressed on; paneID "" when none
	group   string          // the boundary in focus (boundaryGroup.key)
	sel     int             // the cursor on a screen's list
	form    boundForm
	plan    boundPlan
	start   boundStart
	armed   string // the detail screen's r, x, f or d, pressed once
	refused string // the boundary a launch from the list was refused by (key); n and e fix it
	busy    bool   // a declare or restart is running
	note    string // a refusal or a result, shown where the keys are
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
func (m menuModel) withBoundaries(acts *boundaryActs) menuModel {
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
	case bsList:
		return m.listKey(k)
	case bsMove:
		return m.moveKey(k)
	}
	return m, nil
}

// boundUpdate takes the screens' own messages.
func (m menuModel) boundUpdate(msg boundMsg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case boundModels:
		f := &m.bui.form
		var focused boundFormRow
		if f.picker != "" {
			rows := f.pickerRows()
			focused = rows[min(f.pickSel, len(rows)-1)]
		}
		if m.bui.form.offers != nil {
			m.bui.form.offers[msg.engine] = append([]string{}, msg.models...)
		}
		if f.picker != "" {
			f.focusPickerRow(focused)
		}
		if m.bui.start.offers != nil {
			m.bui.start.offers[msg.engine] = append([]string{}, msg.models...)
		}
	case boundMCPOffers:
		m.bui.form.mcpOffers = msg.offers
	case boundFolderDone:
		if m.bui.form.folder == msg.input {
			m.bui.form.folder, m.bui.form.cands = msg.to, msg.cands
		}
	case boundReplan:
		return m.replanned(msg), nil
	case boundDone:
		m.bui.groups = msg.groups
		if msg.items != nil {
			m.items = msg.items
		}
		m = m.closeBound(msg.note)
		menuDropNamed(m.items) // a folder may have joined a boundary: the next scan says what may be named
		if msg.items != nil {
			return m, m.statusCmd()
		}
	}
	return m, nil
}

// closeBound leaves the screens for their home, with a note on it: the Sessions list, or the
// Boundaries list with the boundary in focus still selected.
func (m menuModel) closeBound(note string) menuModel {
	if m.bui.home == bsList {
		key := m.bui.group
		m.bui = menuBoundUI{groups: m.bui.groups, home: bsList, screen: bsList, group: key, note: note}
		m.bui.sel = max(slices.IndexFunc(m.bui.groups, func(g boundaryGroup) bool { return g.key() == key }), 0)
		m.armed = -1
		return m.regroup()
	}
	m.bui = menuBoundUI{groups: m.bui.groups}
	m.note, m.armed = note, -1
	return m.regroup()
}

// shiftKey is how a key that needs shift is printed.
func shiftKey(k string) string { return brand.ShiftKey(k) }
