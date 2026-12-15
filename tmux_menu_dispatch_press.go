package main

import (
	tea "charm.land/bubbletea/v2"
)

// The form's keys on a field other than the task, and in the open engine list.

// widgetFieldKey is a key on a field other than the task.
func (m menuModel) widgetFieldKey(key string) (tea.Model, tea.Cmd) {
	f := &m.disp.form
	by := map[string]int{"left": -1, "right": 1}[key]
	press := key == "enter" || key == "space"
	switch f.field {
	case wfEngine:
		if by != 0 {
			return m.widgetCycleEngine(by), nil
		}
		if press {
			f.list, f.listSel = true, 0
			for i, o := range m.widgetEngines() {
				if o.name == f.engine {
					f.listSel = i
				}
			}
		}
	case wfModel:
		switch {
		case by != 0:
			return m.widgetCycleModel(by), nil
		case press && f.engine == "opencode":
			m.note = "opencode starts on the model its project's opencode.json names, else the last one used: there is none to choose here"
		case press && f.engine != "":
			return m.modelListOpen(), nil
		}
	case wfWorktree:
		switch {
		case press && !f.repo:
			m.note = worktreeNeedsRepo(f.at)
		case press:
			f.worktree = !f.worktree
		}
	default: // a button
		switch {
		case by != 0:
			f.field = min(max(f.field+by, wfStart), wfCancel)
		case press && f.field == wfStart:
			return m.widgetStart()
		case press && f.field == wfSave:
			return m.widgetSave(), nil
		case press:
			return m.widgetClose(), nil
		}
	}
	return m, nil
}

// widgetListKey is a key in the open engine list.
func (m menuModel) widgetListKey(key string) (tea.Model, tea.Cmd) {
	f := &m.disp.form
	opts := m.widgetEngines()
	if len(opts) == 0 {
		f.list = false
		return m, nil
	}
	f.listSel = min(f.listSel, len(opts)-1)
	switch key {
	case "esc":
		f.list = false
	case "up", "shift+tab":
		f.listSel = (f.listSel + len(opts) - 1) % len(opts)
	case "down", "tab":
		f.listSel = (f.listSel + 1) % len(opts)
	case "enter", "space":
		if o := opts[f.listSel]; o.why != "" {
			m.note = m.act.dispatch.refuse(o.name)
		} else {
			f.list = false
			return m.widgetSetEngine(o.name), nil
		}
	}
	return m, nil
}
