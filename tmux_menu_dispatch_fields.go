package main

import (
	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"
)

// The form's fields as drawn, the hint under the list for the field with the cursor, and what a
// click on the form does.

// widgetTask is the task in w cells: the end of one longer than that, with the caret on the field.
func (m menuModel) widgetTask(st gateStyle, w int) string {
	on := m.disp.form.field == wfTask
	if m.disp.draft == "" && !on {
		return st.faint(runewidth.Truncate("what the new session should do", max(w, 0), "…"))
	}
	text := st.text(widthTail(m.disp.draft, max(w-1, 1)))
	if on {
		text += st.fg(st.th.Focus).Render("▏")
	}
	return text
}

// widgetChoice is a value that ←/→ changes, or empty in the warning colour when there is none.
func (m menuModel) widgetChoice(st gateStyle, field int, value, empty string) string {
	if value == "" {
		return st.fg(st.th.Warning).Render(empty)
	}
	arrow := st.faint
	if m.disp.form.field == field {
		arrow = func(s string) string { return st.fg(st.th.Focus).Bold(true).Render(s) }
	}
	return arrow("‹ ") + st.text(value) + arrow(" ›")
}

// widgetOpt is one line of the open engine list.
func (m menuModel) widgetOpt(st gateStyle, o dispatchOpt, on bool, iw int) string {
	name := runewidth.FillRight(termSafe(o.name), 12)
	if o.why != "" {
		why := o.why
		if iw < 64 { // the compact form: the reason in short, whole
			why = dispatchNoTaskShort
		}
		return inlineRow(st, on, o.name == m.disp.form.engine, true, name, " "+why)
	}
	return inlineRow(st, on, o.name == m.disp.form.engine, false, name, "")
}

// widgetInput is text being typed in w cells: its end, the caret, and what to type while empty.
func widgetInput(st gateStyle, text, empty string, w int) string {
	caret := st.fg(st.th.Focus).Render("▏")
	if text == "" {
		return caret + st.faint(runewidth.Truncate(empty, max(w-1, 0), "…"))
	}
	return st.text(widthTail(termSafe(text), max(w-1, 1))) + caret
}

func (m menuModel) widgetModelValue(st gateStyle, w int) string {
	f := m.disp.form
	if f.typing {
		return widgetInput(st, f.typed, "a model id", w)
	}
	name := "default"
	if f.model != "" {
		name = termSafe(shortModel(f.model))
	}
	_, asked := m.disp.offers[f.engine]
	switch {
	case f.engine == "":
		return st.faint("choose an engine first")
	case f.engine == "opencode":
		return st.text("model from opencode.json") + st.faint("   opencode's own choice")
	case f.rules() != nil && len(m.widgetModels()) == 0 && asked:
		return st.fg(st.th.Warning).Render("nothing to offer: the boundary lists only patterns, and " + termSafe(f.engine) + " lists no model one matches")
	case !asked:
		return m.widgetChoice(st, wfModel, name, "") + st.faint("   listing "+termSafe(f.engine)+" models…")
	}
	return m.widgetChoice(st, wfModel, name, "")
}

func (m menuModel) widgetFolder(st gateStyle, w int) string {
	f := m.disp.form
	if f.folder.on {
		return widgetInput(st, f.folder.input, "a folder: type a path, or choose below", w)
	}
	value := st.text(termSafe(tildeHome(f.at)))
	if f.branch != "" {
		value += "  " + st.muted(m.branchMark()+termSafe(f.branch))
	}
	if f.dir == "" {
		value += st.faint("   the highlighted session's")
	}
	return value
}

func (m menuModel) widgetWorktree(st gateStyle) string {
	f := m.disp.form
	if !f.repo {
		return st.faint("[ ] new worktree") + st.fg(st.th.Warning).Render("   not a git repository")
	}
	return st.text(tick(f.worktree) + " start in a new worktree")
}

// branchMark goes before a branch's name.
func (m menuModel) branchMark() string {
	if m.motion.prefs.ASCII {
		return "on "
	}
	return "⎇ "
}

// widgetHints is the hint line for the field with the cursor.
func (m menuModel) widgetHints() []string {
	f := m.disp.form
	fields := "↑↓ tab fields"
	switch {
	case f.folder.on:
		return []string{"⏎ use it", "tab complete", "← up a level", "↑↓ choose", "esc keep the folder", "type a path"}
	case f.typing:
		return []string{"type a model id", "⏎ use it", "esc back to the list"}
	case f.list || f.models:
		return []string{"↑↓ choose", "⏎ take it", "esc back to the form"}
	case f.field == wfTask:
		return []string{"type a task", "⏎ start a session on it", "ctrl-u clear", fields}
	case f.field == wfEngine:
		return []string{"←→ change", "⏎ list the engines", fields}
	case f.field == wfModel:
		return []string{"←→ change", "⏎ list the models", fields}
	case f.field == wfFolder:
		return []string{"⏎ choose a folder, or type a path", fields}
	case f.field == wfWorktree:
		return []string{"space switch it", fields}
	}
	return []string{"←→ button", "⏎ press it", fields}
}

// widgetClick is a click while the form is open: a field takes the cursor, a line of the engine
// list is taken, a button is pressed. The list behind the form does nothing.
func (m menuModel) widgetClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	p, ok := m.widgetPanel(gateStyle{m.motion.theme()})
	line, x := msg.Y-p.y, msg.X-p.x
	if !ok || line < 0 || line >= len(p.lines) || x < 0 || x >= p.w || p.fields[line] < 0 {
		return m, nil
	}
	f := &m.disp.form
	if opt := p.opts[line]; opt >= 0 {
		switch {
		case f.models:
			f.modelSel = opt
			return m.widgetModelListKey("enter"), nil
		case f.folder.on:
			f.folder.sel = opt
			return m.folderTake(), nil
		}
		f.listSel = opt
		return m.widgetListKey("enter")
	}
	if f.inline() && p.fields[line] == f.field {
		return m, nil // the open input's own line
	}
	f.closeInline()
	if f.field = p.fields[line]; f.field != wfStart {
		return m, nil
	}
	for i, b := range p.buttons {
		if x >= b[0] && x < b[1] {
			f.field = wfStart + i
			return m.widgetFieldKey("enter")
		}
	}
	return m, nil
}
