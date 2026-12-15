package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	eng "partyline.sh/partyline/internal/engine"
)

// The Model field's list, open under the field as the engine list is: the default, the models
// known for the engine, and a last row that turns the field into an input for a model id. In a
// boundary's folder the list is what the boundary allows and no id is typed.

// modelOther is the list's last row, not a model.
const modelOther = "\x00other"

// modelRows is the open list's rows: widgetModels, then modelOther outside a boundary.
func (m menuModel) modelRows() []string {
	rows := m.widgetModels()
	if m.disp.form.rules() == nil {
		rows = append(rows, modelOther)
	}
	return rows
}

// modelSource says where a listed model comes from, "" for one the engine itself listed.
func (m menuModel) modelSource(id string) string {
	e := m.disp.form.engine
	known := m.disp.known[e]
	switch {
	case id == "" || id == modelOther || slices.Contains(m.disp.offers[e], id) || m.disp.form.rules() != nil:
		return ""
	case slices.Contains(known.used, id):
		return "used before"
	case slices.Contains(known.aliases, id):
		return "alias"
	}
	return "typed"
}

func (m menuModel) modelListOpen() menuModel {
	f := &m.disp.form
	f.closeInline()
	f.models, f.modelSel = true, max(slices.Index(m.modelRows(), f.model), 0)
	return m
}

// modelRowAt is the row the open list's cursor is on, and modelRowTo puts it back there once
// the rows have changed under it (an engine's models arrive while the list is open).
func (m menuModel) modelRowAt() string {
	rows := m.modelRows()
	if f := m.disp.form; f.models && f.modelSel < len(rows) {
		return rows[f.modelSel]
	}
	return ""
}

func (m menuModel) modelRowTo(row string) menuModel {
	if f := &m.disp.form; f.models {
		f.modelSel = max(slices.Index(m.modelRows(), row), 0)
	}
	return m
}

// widgetModelListKey is a key in the open model list.
func (m menuModel) widgetModelListKey(key string) menuModel {
	f := &m.disp.form
	rows := m.modelRows()
	if len(rows) == 0 {
		f.models = false
		return m
	}
	f.modelSel = min(f.modelSel, len(rows)-1)
	switch key {
	case "esc":
		f.models = false
	case "up", "shift+tab":
		f.modelSel = (f.modelSel + len(rows) - 1) % len(rows)
	case "down", "tab":
		f.modelSel = (f.modelSel + 1) % len(rows)
	case "enter", "space":
		if f.models = false; rows[f.modelSel] == modelOther {
			f.typing, f.typed, f.why = true, "", ""
		} else {
			f.model = rows[f.modelSel]
		}
	}
	return m
}

// modelTyped is text as the model input keeps it: one line, no longer than a model id can be.
func modelTyped(s string) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > eng.ModelIDMax {
		return string(r[:eng.ModelIDMax])
	}
	return s
}

// widgetTypedKey is a key while a model id is typed: ⏎ takes an id the launch would take, and
// says why under the field when it would not; esc goes back to the list.
func (m menuModel) widgetTypedKey(k tea.KeyPressMsg) menuModel {
	f := &m.disp.form
	switch k.String() {
	case "esc":
		f.typing, f.typed, f.why = false, "", ""
		f.models, f.modelSel = true, len(m.modelRows())-1
	case "enter":
		id := strings.TrimSpace(f.typed)
		if err := m.act.dispatch.checkModel(f.engine, id); err != nil {
			f.why = strings.TrimPrefix(firstLineOf(err.Error()), "--model ")
			return m
		}
		f.model, f.typing, f.typed, f.why = id, false, "", ""
	case "ctrl+u":
		f.typed, f.why = "", ""
	case "backspace":
		if r := []rune(f.typed); len(r) > 0 {
			f.typed, f.why = string(r[:len(r)-1]), ""
		}
	default:
		if k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && k.Text != "" {
			f.typed, f.why = modelTyped(f.typed+dispatchText(k.Text)), ""
		}
	}
	return m
}
