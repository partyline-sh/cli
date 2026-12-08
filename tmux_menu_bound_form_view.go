package main

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// How the boundary form is drawn (tmux_menu_bound_form.go): one row per field, the engines and the
// models as ticks, the cursor on the row being changed.

func (m menuModel) formView() tea.View {
	st := gateStyle{m.motion.theme()}
	f := m.bui.form
	title := "NEW BOUNDARY"
	if f.edit != nil {
		title = "EDIT BOUNDARY  " + f.edit.title()
	}
	var body []string
	focus, last := 0, ""
	for i, r := range f.rows() {
		on := i == f.sel
		if r.kind != last && (r.kind == "engine" || r.kind == "model" && last != "model" || r.kind == "pattern" && last != "model") {
			switch r.kind {
			case "engine":
				body = append(body, "", "  "+st.muted("Engines   which may start here"))
			default:
				body = append(body, "", "  "+st.muted("Models    which those engines may use (the full id; * stands for any run of characters)"))
			}
		}
		last = r.kind
		var line string
		switch r.kind {
		case "name":
			line = "Name      " + st.text(f.name)
			if on {
				line += st.fg(st.th.Focus).Render("█")
			}
			if f.name == "" {
				line += st.muted("   type a name")
			}
		case "engine":
			line = "  " + tick(slices.Contains(f.engines, r.value)) + " " + r.value
			if _, asking := f.offers[r.value]; slices.Contains(f.engines, r.value) && !asking {
				line += st.muted("   asking it for its models…")
			}
		case "model":
			line = "  " + tick(slices.Contains(f.models, r.value)) + " " + menuCell(r.value, 28) + " " + st.muted(r.from)
		case "pattern":
			line = "  + " + st.text(f.typed)
			if on {
				line += st.fg(st.th.Focus).Render("█")
			}
			if f.typed == "" {
				line += st.muted("   type a model id or pattern, ⏎ adds it")
			}
		case "default":
			def := f.def
			if def == "" {
				def = st.muted("none: a session names its model")
			}
			body = append(body, "")
			line = "Starts on " + def + st.muted("   space changes it")
		case "save":
			line = "[ Save ]"
			if f.name == "" {
				line += st.muted("   needs a name")
			}
		}
		if on {
			focus = len(body)
		}
		body = append(body, cursorLine(st, on, line))
	}
	return m.boundFrame(title, body, focus, "↑↓ move", "space tick", "⏎ on Save saves")
}

func tick(on bool) string {
	if on {
		return "[x]"
	}
	return "[ ]"
}
