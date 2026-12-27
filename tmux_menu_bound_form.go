package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The boundary form: a name, the engines that may start, the models they may use (what each
// allowed engine lists on this machine, plus preserved rules),
// and the model a session starts on. Save is `ptln boundary new` or `edit`'s own function.

type boundForm struct {
	enginesMode, modelsMode, mcpMode policyMode
	edit                             *boundaryGroup // the boundary being edited; nil for a new one
	nameEdited                       bool           // the user changed Name; folder changes no longer replace it
	name                             string
	engines                          []string
	models                           []string   // selected ids and preserved patterns
	def                              string     // the default model, "" for none
	typed                            string     // the model-id row's text
	drop                             []string   // folders held, marked to be taken out on Save
	add                              string     // a folder to add on Save, once what it does is shown
	folder                           string     // the add-folder row's text
	cands                            []string   // what tab found for it
	mcp                              []string   // the MCP servers ticked (tmux_menu_bound_form_mcp.go)
	mcpOffers                        []mcpOffer // what the engines' configuration offers
	offers                           map[string][]string
	picker                           string // engines or models; empty for the form
	pickSel                          int
	sel                              int
}

type boundFormRow struct {
	kind  string // form field or picker control
	value string
	from  string // the engine that listed a model
}

func (f boundForm) rows() []boundFormRow {
	if f.picker != "" {
		return f.pickerRows()
	}
	rows := append(f.formFolderRows(), boundFormRow{kind: "name"}, boundFormRow{kind: "engines"}, boundFormRow{kind: "models"})
	rows = append(rows, boundFormMCPRows(f)...)
	return append(rows, boundFormRow{kind: "default"}, boundFormRow{kind: "save"})
}

// defaults is what the default model can be: a ticked model with no * in it, or none.
func (f boundForm) defaults() []string {
	out := []string{""}
	if f.modelsMode == policyAny {
		return out
	}
	for _, m := range f.models {
		if !strings.Contains(m, "*") {
			out = append(out, m)
		}
	}
	return out
}

// openForm opens the form on g (nil: a new boundary); back is where esc returns.
func (m menuModel) openForm(g *boundaryGroup, back boundScreen) (menuModel, tea.Cmd) {
	f := boundForm{enginesMode: policyAny, modelsMode: policyAny, offers: map[string][]string{}}
	if g != nil {
		f.edit, f.name, f.def = g, g.Name, g.DefaultModel
		f.enginesMode, f.modelsMode, f.mcpMode = g.EnginesMode, g.ModelsMode, g.MCPMode
		f.engines, f.models = slices.Clone(g.Engines), slices.Clone(g.Models)
		f.mcp = slices.Clone(g.MCP)
	}
	m.bui.form, m.bui.screen, m.bui.back, m.bui.sel = f, bsForm, back, 0
	return m, tea.Batch(m.askMCP(g), m.askPickerModels())
}

// askModels asks an engine for its models off the paint path, once per form.
func (m menuModel) askModels(engine string) tea.Cmd {
	list := m.act.bound.models
	return func() tea.Msg { return boundModels{engine: engine, models: list(engine)} }
}

func (m menuModel) formKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.bui.form.picker != "" {
		return m.formPickerKey(k)
	}
	armed := m.bui.armed // Save that takes a folder out is armed first, and done on y
	m.bui.armed = ""
	rows := m.bui.form.rows()
	m.bui.form.sel = min(m.bui.form.sel, len(rows)-1)
	r := rows[m.bui.form.sel]
	if r.kind == "folder" || r.kind == "addfolder" {
		nm, cmd, taken := m.folderKey(k, r)
		if taken {
			return nm, cmd
		}
	}
	f := &m.bui.form
	key := k.String()
	switch {
	case key == "esc":
		if m.bui.back == bsNone || m.bui.back == bsList {
			return m.closeBound(""), nil
		}
		m.bui.screen, m.bui.sel = m.bui.back, 0
		return m, nil
	case key == "up" || key == "shift+tab":
		f.sel = (f.sel + len(rows) - 1) % len(rows)
	case key == "down" || key == "tab":
		f.sel = (f.sel + 1) % len(rows)
	case r.kind == "name":
		return m.formType(k)
	case (r.kind == "engines" || r.kind == "models") && key == "enter":
		f.picker, f.pickSel = r.kind, 0
	case r.kind == "mcp" && (key == "space" || key == "enter"):
		f.toggleMCP(r.value)
	case r.kind == "default" && (key == "space" || key == "enter" || key == "right" || key == "left"):
		opts := f.defaults()
		step := 1
		if key == "left" {
			step = len(opts) - 1
		}
		f.def = opts[(max(slices.Index(opts, f.def), 0)+step)%len(opts)]
	case r.kind == "save" && armed == "save" && k.Text == menuConfirmKey:
		if !m.keys.deliberate() {
			m.bui.armed, m.bui.note = armed, tooSoon
			return m, nil
		}
		return m.saveForm()
	case r.kind == "save" && key == "enter" && len(f.drop) > 0:
		m.bui.armed = "save"
		m.keys.arm()
		m.bui.note = "y saves the rules and " + strings.TrimPrefix(m.saveNote(*f), "saving ") + ". Any other key keeps the form open"
	case r.kind == "save" && key == "enter":
		return m.saveForm()
	}
	return m, nil
}

// formType edits the name; Enter advances to Engines.
func (m menuModel) formType(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := &m.bui.form
	switch k.String() {
	case "backspace":
		if r := []rune(f.name); len(r) > 0 {
			f.name = string(r[:len(r)-1])
			f.nameEdited = true
		}
	case "enter":
		f.sel++
	default:
		if k.Text != "" && len([]rune(f.name)) < 120 {
			f.name += k.Text
			f.nameEdited = true
		}
	}
	return m, nil
}

// saveForm saves through the command's own function and goes where the form was opened from: the
// confirmation for the session B was pressed on, else the list.
func (m menuModel) saveForm() (tea.Model, tea.Cmd) {
	f := m.bui.form
	if f.enginesMode != policyAny && len(f.engines) == 0 || f.modelsMode != policyAny && len(f.models) == 0 {
		m.bui.note = "Choose at least one engine and model, or choose Any for each empty rule"
		return m, nil
	}
	name := strings.TrimSpace(f.name)
	if f.edit == nil && name == "" && f.add != "" {
		name = boundaryFolderName(m.act.bound.groups(), f.add)
	}
	flags := map[string]string{"--engines": policyFlag(f.enginesMode, f.engines), "--models": policyFlag(f.modelsMode, f.models), "--default-model": f.def, "--mcp": mcpPolicyFlag(f.mcpMode, f.mcp)}
	var err error
	printed := ""
	if f.edit != nil {
		flags["--name"] = name
		printed, err = m.act.bound.edit(*f.edit, flags)
	} else {
		printed, err = m.act.bound.create(name, flags)
	}
	if err != nil {
		m.bui.note = firstLineOf(err.Error())
		return m, nil
	}
	m.bui.groups = m.act.bound.groups()
	rulesChanged := f.edit != nil && f.ruleGroup().rulesHash() != f.edit.tidy().rulesHash()
	if nm, ok := m.foldersAfterSave(f, name, rulesChanged); ok {
		if warn := saveWarnings(printed); warn != "" {
			if nm.bui.screen == bsNone {
				nm.note = strings.TrimSpace(nm.note + " " + warn)
			} else {
				nm.bui.note = strings.TrimSpace(nm.bui.note + " " + warn)
			}
		}
		return nm, nil
	}
	if warn := saveWarnings(printed); warn != "" { // what `ptln boundary edit` warns of, on screen
		if m.bui.back == bsDetail {
			if m = m.backToDetail(f, name); m.bui.screen == bsDetail {
				m.bui.note = warn
				return m, nil
			}
		}
		return m.closeBound("Boundary " + name + " saved. " + warn), nil
	}
	if m.bui.back == bsPicker && m.bui.sess.paneID != "" {
		for _, g := range m.bui.groups {
			if strings.EqualFold(g.Name, name) {
				return m.openConfirm(g), nil
			}
		}
	}
	if m.bui.back == bsDetail {
		if m = m.backToDetail(f, name); m.bui.screen == bsDetail {
			return m, nil
		}
	}
	return m.closeBound("Boundary " + name + " saved. Put a session in it with " + menuBoundaryKey + " on its row, or start one with n on the boundary's row."), nil
}

// Compare the rules Save sends, leaving dormant checklist selections out of Any policies.
func (f boundForm) ruleGroup() boundaryGroup {
	g := boundaryGroup{EnginesMode: f.enginesMode, ModelsMode: f.modelsMode, MCPMode: f.mcpMode, Engines: f.engines, Models: f.models, DefaultModel: f.def, MCP: f.mcp}
	if g.EnginesMode == policyAny {
		g.Engines = nil
	}
	if g.ModelsMode == policyAny {
		g.Models = nil
	}
	if g.MCPMode == policyAny {
		g.MCP = nil
	}
	return g.tidy()
}
