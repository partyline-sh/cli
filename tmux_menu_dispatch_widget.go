package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The new-session form: what it holds, how it opens and closes, and its keys. It is drawn over
// the Sessions list (tmux_menu_dispatch_panel.go); what each field offers is in
// tmux_menu_dispatch_opts.go.

// The form's fields, in tab order. The three buttons share a row.
const (
	wfTask = iota
	wfEngine
	wfModel
	wfFolder
	wfWorktree
	wfStart
	wfSave
	wfCancel
	wfCount
)

// dispatchForm is the open form: the choice being made, where it would start, and the cursor.
type dispatchForm struct {
	dispatchChoice
	dispatchPlace
	bound   *dispatchBound // the data boundary the folder is in, nil for none
	field   int
	list    bool // the engine list is open
	listSel int
	// The Model field's list and the id typed from its last row (tmux_menu_dispatch_models.go),
	// and the Folder field's input and its menu (tmux_menu_dispatch_folder.go). Nothing here
	// leaves the form: no other program draws while it is open.
	models   bool
	modelSel int
	typing   bool
	typed    string
	why      string // why what was typed was not taken, under its field
	folder   folderEdit
}

// inline: a list or an input is open under a field.
func (f dispatchForm) inline() bool { return f.list || f.models || f.typing || f.folder.on }

// closeInline closes whatever is open under a field, with nothing taken.
func (f *dispatchForm) closeInline() {
	f.list, f.models, f.typing, f.typed, f.why, f.folder = false, false, false, "", "", folderEdit{}
}

// widgetOpen opens the form on the saved choice and asks each engine a task can be typed into
// for its models, once per menu.
func (m menuModel) widgetOpen() (menuModel, tea.Cmd) {
	d := m.act.dispatch
	m.disp.focus, m.filtering = true, false
	m.disp.form = dispatchForm{dispatchChoice: m.disp.dispatchChoice}
	m = m.dispatchSync()
	var cmds []tea.Cmd
	for _, e := range d.engines() {
		if _, asked := m.disp.offers[e]; !asked && d.refuse(e) == "" && e != "opencode" { // opencode's model is not chosen here
			cmds = append(cmds, func() tea.Msg { return dispatchModels{engine: e, models: d.models(e), known: d.known(e)} })
		}
	}
	return m, tea.Batch(cmds...)
}

// widgetClose closes the form. The task typed so far is kept; the choice is not.
func (m menuModel) widgetClose() menuModel {
	m.disp.focus, m.disp.form = false, dispatchForm{}
	return m
}

// widgetField is the field with the cursor: the task alone where the form cannot be drawn.
func (m menuModel) widgetField() int {
	if !m.widgetDrawn() {
		return wfTask
	}
	return m.disp.form.field
}

// widgetDrawn: the window has room for the form.
func (m menuModel) widgetDrawn() bool {
	_, ok := m.widgetPanel(gateStyle{m.motion.theme()})
	return ok
}

// widgetStep is the field above or below: the buttons are one row.
func widgetStep(field, by int) int {
	return (min(field, wfStart) + by + wfStart + 1) % (wfStart + 1)
}

// widgetKey is a key pressed while the form is open.
func (m menuModel) widgetKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := &m.disp.form
	key := k.String()
	field, drawn := m.widgetField(), m.widgetDrawn()
	switch {
	case key == "ctrl+c" || key == "ctrl+\\":
		return m.back()
	case f.folder.on && drawn:
		return m.widgetFolderKey(k)
	case f.typing && drawn:
		return m.widgetTypedKey(k), nil
	case key == "ctrl+u":
		m.disp.draft = ""
	case f.list && drawn:
		return m.widgetListKey(key)
	case f.models && drawn:
		return m.widgetModelListKey(key), nil
	case key == "esc":
		return m.widgetClose(), nil
	case key == "tab" && drawn:
		f.field = (f.field + 1) % wfCount
	case key == "shift+tab" && drawn:
		f.field = (f.field + wfCount - 1) % wfCount
	case key == "down" && drawn:
		f.field = widgetStep(f.field, +1)
	case key == "up" && drawn:
		f.field = widgetStep(f.field, -1)
	case field == wfTask:
		switch key {
		case "enter":
			return m.widgetStart()
		case "backspace":
			if r := []rune(m.disp.draft); len(r) > 0 {
				m.disp.draft = string(r[:len(r)-1])
			}
		default:
			if k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 { // a chord is not text
				m = m.dispatchAdd(k.Text)
			}
		}
	case field == wfFolder:
		return m.widgetFolderField(k)
	default:
		return m.widgetFieldKey(key)
	}
	return m, nil
}

// widgetPaste is pasted text: into the task, or into the input open under a field.
func (m menuModel) widgetPaste(text string) (tea.Model, tea.Cmd) {
	f := &m.disp.form
	switch {
	case !m.disp.focus:
	case f.folder.on && m.widgetDrawn():
		return m.folderType(text)
	case f.typing && m.widgetDrawn():
		f.typed, f.why = modelTyped(f.typed+text), ""
	case m.widgetField() == wfTask:
		m = m.dispatchAdd(text)
	}
	return m, nil
}

// widgetSave keeps the form's choice for the next task and the next menu, and closes the form.
func (m menuModel) widgetSave() menuModel {
	m.disp.dispatchChoice = m.disp.form.dispatchChoice
	m.note = "✓ kept for the next task"
	if err := m.act.dispatch.save(m.disp.dispatchChoice, ""); err != nil {
		m.note = "kept for this menu only: " + firstLineOf(err.Error())
	}
	return m.widgetClose()
}

// widgetStart starts a session on the task with the form's choice, which becomes the saved one,
// and closes the form. What is typed after this is the next task.
func (m menuModel) widgetStart() (tea.Model, tea.Cmd) {
	d := m.act.dispatch
	f := m.disp.form
	task := strings.TrimSpace(m.disp.draft)
	switch {
	case m.disp.busy:
		m.note = "a session is still starting: this one can start once it has"
		return m, nil
	case task == "":
		m.disp.form.field = wfTask
		m.note = "type a task first: a new session starts on it"
		return m, nil
	case f.engine == "":
		m.note = "nothing to start: this boundary allows no engine that can take a task (" + strings.Join(dispatchTaskEngines, ", ") + ")"
		return m, nil
	}
	if why := d.refuse(f.engine); why != "" {
		m.note = why
		return m, nil
	}
	m.disp.dispatchChoice = f.dispatchChoice
	_ = d.save(f.dispatchChoice, f.at) // not kept is no reason to hold the session back
	m.disp.busy, m.disp.sent, m.disp.draft = true, m.disp.draft, ""
	req := dispatchRequest{prompt: task, dir: f.at, engine: f.engine, model: f.model, worktree: f.worktree && f.repo}
	return m.widgetClose(), func() tea.Msg {
		note, err := d.start(req)
		done := dispatchDone{note: note, err: err, dir: req.dir, engine: req.engine}
		if err == nil {
			done.items = d.reload()
		}
		return done
	}
}
