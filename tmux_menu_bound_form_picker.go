package main

import (
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	eng "partyline.sh/partyline/internal/engine"
)

func (f boundForm) allowedEngines() []string {
	return (boundary{EnginesMode: f.enginesMode, Engines: f.engines}).engineChoices()
}

func (f boundForm) pickerRows() []boundFormRow {
	rows := []boundFormRow{{kind: "any"}}
	if f.picker == "engines" {
		for _, e := range eng.Names() {
			rows = append(rows, boundFormRow{kind: "engine", value: e})
		}
	} else {
		shown := map[string]bool{}
		for _, e := range f.allowedEngines() {
			rows = append(rows, boundFormRow{kind: "heading", value: e})
			for _, id := range f.offers[e] {
				rows = append(rows, boundFormRow{kind: "model", value: id, from: e})
				shown[id] = true
			}
		}
		for _, rule := range f.models {
			if !shown[rule] {
				rows = append(rows, boundFormRow{kind: "preserved", value: rule})
				shown[rule] = true
			}
		}
		rows = append(rows, boundFormRow{kind: "modelid"})
	}
	return append(rows, boundFormRow{kind: "done"})
}

// Picker keys are local to the form: arrows/tab move, space toggles, enter adds an id or
// returns, esc returns, backspace edits an id. No letter command shadows D's list keys.
func (m menuModel) formPickerKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := &m.bui.form
	if k.IsRepeat {
		return m, nil
	}
	rows := f.pickerRows()
	f.pickSel = min(f.pickSel, len(rows)-1)
	r := rows[f.pickSel]
	key := k.String()
	switch {
	case key == "esc" || key == "enter" && r.kind != "modelid":
		f.picker, f.typed = "", ""
	case key == "up" || key == "shift+tab":
		f.movePicker(rows, -1)
	case key == "down" || key == "tab":
		f.movePicker(rows, 1)
	case r.kind == "modelid":
		switch key {
		case "backspace":
			if text := []rune(f.typed); len(text) > 0 {
				f.typed = string(text[:len(text)-1])
			}
		case "enter":
			id := strings.TrimSpace(f.typed)
			if !eng.IsModelID(id) || strings.Contains(id, "*") || checkModelPattern(id) != nil {
				m.bui.note = "Enter a model id (no spaces or wildcards)"
				return m, nil
			}
			f.modelsMode = policyList
			if !slices.Contains(f.models, id) {
				f.models = append(f.models, id)
			}
			f.typed = ""
			f.focusPickerRow(r)
			m.clearExcludedDefault()
		default:
			if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && utf8.RuneCountInString(f.typed)+utf8.RuneCountInString(k.Text) <= eng.ModelIDMax {
				f.typed += k.Text
			}
		}
	case key == "space" && r.kind == "any":
		mode := &f.modelsMode
		if f.picker == "engines" {
			mode = &f.enginesMode
		}
		if *mode == policyAny {
			*mode = policyList
		} else {
			*mode = policyAny
		}
		if f.picker == "models" {
			m.clearExcludedDefault()
		}
		if f.picker == "engines" {
			return m, m.askPickerModels()
		}
	case key == "space" && r.kind == "engine":
		if why := boundaryEngineReason(r.value); why != "" && (f.enginesMode == policyAny || !slices.Contains(f.engines, r.value)) {
			m.bui.note = "Cannot add " + r.value + ": " + why
			return m, nil
		}
		if f.enginesMode == policyAny {
			f.engines = nil
		}
		f.enginesMode = policyList
		toggleFormValue(&f.engines, r.value)
		return m, m.askPickerModels()
	case key == "space" && (r.kind == "model" || r.kind == "preserved"):
		if f.modelsMode == policyAny && r.kind == "preserved" {
			toggleFormValue(&f.models, r.value)
			f.focusPickerRow(r)
			return m, nil
		}
		wasAny := f.modelsMode == policyAny
		f.modelsMode = policyList
		coveredBy := ""
		if r.kind == "model" {
			for _, pattern := range f.models {
				if pattern != r.value && modelPatternMatches(pattern, r.value) {
					coveredBy = pattern
					break
				}
			}
		}
		selected := slices.Contains(f.models, r.value)
		// Selecting from Any keeps the visible rules and activates this choice.
		// A covered catalog row does not need an additional literal rule.
		if selected && !wasAny || !selected && coveredBy == "" {
			toggleFormValue(&f.models, r.value)
		}
		if !slices.Contains(f.models, r.value) && coveredBy != "" {
			m.bui.note = "Covered by " + coveredBy + "; remove that rule to exclude " + r.value
		}
		f.focusPickerRow(r)
		m.clearExcludedDefault()
	}
	return m, nil
}

func toggleFormValue(list *[]string, value string) {
	if i := slices.Index(*list, value); i >= 0 {
		*list = slices.Delete(*list, i, i+1)
	} else {
		*list = append(*list, value)
	}
}

func (m *menuModel) clearExcludedDefault() {
	f := &m.bui.form
	b := boundary{ModelsMode: f.modelsMode, Models: f.models}
	if f.def != "" && !b.allowsModel(f.def) {
		m.bui.note = "Cleared default model " + f.def + ": excluded by the model rules"
		f.def = ""
	}
}

func (m menuModel) askPickerModels() tea.Cmd {
	var cmds []tea.Cmd
	for _, e := range m.bui.form.allowedEngines() {
		if _, asked := m.bui.form.offers[e]; !asked {
			m.bui.form.offers[e] = nil
			cmds = append(cmds, m.askModels(e))
		}
	}
	return tea.Batch(cmds...)
}

func (m menuModel) formPickerView() tea.View {
	st := gateStyle{m.motion.theme()}
	f := m.bui.form
	title, noun, mode := "MODELS", "model", f.modelsMode
	if f.picker == "engines" {
		title, noun, mode = "ENGINES", "engine", f.enginesMode
	}
	var body []string
	focus := 0
	b := boundary{ModelsMode: f.modelsMode, Models: f.models}
	for i, r := range f.pickerRows() {
		line := ""
		switch r.kind {
		case "any":
			line = tick(mode == policyAny) + " Any " + noun
		case "engine":
			line = tick(mode != policyAny && slices.Contains(f.engines, r.value)) + " " + r.value
			if why := boundaryEngineReason(r.value); why != "" {
				line = st.muted(line + "   not part of Any engine: " + why)
			}
		case "heading":
			line = st.muted(r.value)
			if f.offers[r.value] == nil {
				line += st.muted("   reading models…")
			} else if len(f.offers[r.value]) == 0 {
				line += st.muted("   no models listed; add an id below")
			}
		case "model":
			line = tick(mode != policyAny && b.allowsModel(r.value)) + " " + r.value
			if mode != policyAny && !slices.Contains(f.models, r.value) && b.allowsModel(r.value) {
				line += st.muted("   covered by preserved pattern")
			}
		case "preserved":
			line = tick(mode != policyAny) + " " + r.value + st.muted("   preserved rule; space removes")
		case "modelid":
			line = "+ add a model id: " + st.text(f.typed)
			if i == f.pickSel {
				line += st.fg(st.th.Focus).Render("█")
			}
		case "done":
			line = "[ Done ]"
		}
		if i == f.pickSel {
			focus = len(body)
		}
		body = append(body, cursorLine(st, i == f.pickSel, line))
	}
	hints := []string{"↑↓ / tab / shift+tab move", "space toggle", "⏎ done"}
	if f.picker == "models" {
		hints[2] = "⏎ done / add id"
		hints = append(hints, "backspace edit id")
	}
	return m.boundFrame(title, body, focus, hints...)
}

// Model replies and new ids may insert rows above the cursor. Keep the same control focused.
func (f *boundForm) focusPickerRow(row boundFormRow) {
	rows := f.pickerRows()
	for i, r := range rows {
		if r == row {
			f.pickSel = i
			return
		}
	}
	// A saved literal becomes a catalog model when its reply arrives.
	if row.kind == "preserved" || row.kind == "model" {
		for i, r := range rows {
			if (r.kind == "model" || r.kind == "preserved") && r.value == row.value {
				f.pickSel = i
				return
			}
		}
	}
	f.pickSel = min(f.pickSel, len(rows)-1)
}

func (f *boundForm) movePicker(rows []boundFormRow, step int) {
	for {
		f.pickSel = (f.pickSel + len(rows) + step) % len(rows)
		if rows[f.pickSel].kind != "heading" {
			return
		}
	}
}
