package main

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The form keeps engine and model choices in summary rows; MCP and the starting
// model retain their inline controls.

func (m menuModel) formView() tea.View {
	if m.bui.form.picker != "" {
		return m.formPickerView()
	}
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
		if r.kind == "mcpown" {
			body = append(body, "", "  "+st.muted("MCP       servers that may load in its sessions (each runs outside the engine's sandbox)"))
		}
		if (r.kind == "folder" || r.kind == "addfolder") && last == "" {
			body = append(body, "", "  "+st.muted("Folders   the repositories in it; a folder holding another boundary's folder is refused"))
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
		case "folder":
			line = "  " + tildeHome(r.value) + st.muted("   x removes")
			if slices.Contains(f.drop, r.value) {
				line = "  " + st.fg(st.th.Warning).Render(tildeHome(r.value)+"   taken out on Save") + st.muted("   x keeps it")
			}
		case "addfolder":
			line = "Folder    " + st.text(f.folder)
			if on {
				line += st.fg(st.th.Focus).Render("█")
			}
			switch {
			case f.folder == "" && f.add != "":
				line += st.fg(st.th.Warning).Render("   " + tildeHome(f.add) + " joins on Save")
			case f.folder == "":
				line += st.muted("   type a folder, tab completes, ⏎ adds it")
			case len(f.cands) > 0:
				line += "   " + st.muted(strings.Join(f.cands, "   "))
			}
		case "mcpown", "mcp":
			line = mcpFormLine(st, f, r)
		case "engines":
			line = "Engines: " + strings.TrimSpace(policyText(f.enginesMode, f.engines, "")) + " ▸"
		case "models":
			line = "Models: " + formModelsSummary(f) + " ▸"
		case "default":
			def := f.def
			if def == "" {
				def = st.muted(defaultModelLabel(f.modelsMode))
			}
			body = append(body, "")
			line = "Starts on " + def + st.muted("   space changes it")
		case "save":
			line = "[ Save ]"
			if f.name == "" && f.add == "" {
				line += st.muted("   needs a name")
			} else if note := m.saveNote(f); note != "" {
				line += "   " + st.fg(st.th.Warning).Render(note)
			}
		}
		if on {
			focus = len(body)
		}
		body = append(body, cursorLine(st, on, line))
	}
	return m.boundFrame(title, body, focus, "↑↓ move", "⏎ open picker", "space change default/MCP", "tab complete a folder", "x remove a folder", "⏎ on Save saves")
}

func tick(on bool) string {
	if on {
		return "[x]"
	}
	return "[ ]"
}

// Quote listed rules so literal ids such as "any" and "none" cannot look like policy labels.
func formModelsSummary(f boundForm) string {
	if f.modelsMode == policyAny || len(f.models) == 0 {
		return strings.TrimSpace(policyText(f.modelsMode, f.models, ""))
	}
	quoted := make([]string, len(f.models))
	for i, model := range f.models {
		quoted[i] = strconv.Quote(model)
	}
	return strings.Join(quoted, ", ")
}
