package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	eng "partyline.sh/partyline/internal/engine"
)

// The boundary form: a name, the engines that may start, the models they may use (what each
// ticked engine lists on this machine, where partyline can ask it, plus any pattern typed in),
// and the model a session starts on. Save is `ptln boundary new` or `edit`'s own function.

type boundForm struct {
	edit      *boundaryGroup // the boundary being edited; nil for a new one
	name      string
	engines   []string
	models    []string   // ticked, in the order ticked: listed ids and typed patterns
	def       string     // the default model, "" for none
	typed     string     // the pattern row's text
	drop      []string   // folders held, marked to be taken out on Save
	add       string     // a folder to add on Save, once what it does is shown
	folder    string     // the add-folder row's text
	cands     []string   // what tab found for it
	mcp       []string   // the MCP servers ticked (tmux_menu_bound_form_mcp.go)
	mcpOffers []mcpOffer // what the engines' configuration offers
	offers    map[string][]string
	sel       int
}

type boundFormRow struct {
	kind  string // name, engine, model, pattern, default, save
	value string
	from  string // the engine that listed a model
}

func (f boundForm) rows() []boundFormRow {
	rows := append([]boundFormRow{{kind: "name"}}, f.formFolderRows()...)
	for _, e := range eng.Names() {
		rows = append(rows, boundFormRow{kind: "engine", value: e})
	}
	shown := map[string]bool{}
	for _, e := range f.engines {
		for _, m := range f.offers[e] {
			if !shown[m] {
				rows, shown[m] = append(rows, boundFormRow{kind: "model", value: m, from: e}), true
			}
		}
	}
	for _, m := range f.models { // typed patterns, and models no ticked engine lists
		if !shown[m] {
			rows, shown[m] = append(rows, boundFormRow{kind: "model", value: m}), true
		}
	}
	rows = append(rows, boundFormRow{kind: "pattern"})
	rows = append(rows, boundFormMCPRows(f)...)
	return append(rows, boundFormRow{kind: "default"}, boundFormRow{kind: "save"})
}

// defaults is what the default model can be: a ticked model with no * in it, or none.
func (f boundForm) defaults() []string {
	out := []string{""}
	for _, m := range f.models {
		if !strings.Contains(m, "*") {
			out = append(out, m)
		}
	}
	return out
}

// openForm opens the form on g (nil: a new boundary); back is where esc returns.
func (m menuModel) openForm(g *boundaryGroup, back boundScreen) (menuModel, tea.Cmd) {
	f := boundForm{offers: map[string][]string{}}
	if g != nil {
		f.edit, f.name, f.def = g, g.Name, g.DefaultModel
		f.engines, f.models = slices.Clone(g.Engines), slices.Clone(g.Models)
		f.mcp = slices.Clone(g.MCP)
	}
	m.bui.form, m.bui.screen, m.bui.back, m.bui.sel = f, bsForm, back, 0
	cmds := []tea.Cmd{m.askMCP(g)}
	for _, e := range f.engines {
		cmds = append(cmds, m.askModels(e))
	}
	return m, tea.Batch(cmds...)
}

// askModels asks an engine for its models off the paint path, once per form.
func (m menuModel) askModels(engine string) tea.Cmd {
	list := m.act.bound.models
	return func() tea.Msg { return boundModels{engine: engine, models: list(engine)} }
}

func (m menuModel) formKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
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
	case r.kind == "name" || r.kind == "pattern":
		return m.formType(k, r.kind)
	case r.kind == "engine" && (key == "space" || key == "enter"):
		if i := slices.Index(f.engines, r.value); i >= 0 {
			f.engines = slices.Delete(f.engines, i, i+1)
			return m, nil
		}
		f.engines = append(f.engines, r.value)
		if _, asked := f.offers[r.value]; !asked {
			return m, m.askModels(r.value)
		}
	case r.kind == "mcp" && (key == "space" || key == "enter"):
		f.toggleMCP(r.value)
	case r.kind == "model" && (key == "space" || key == "enter"):
		if i := slices.Index(f.models, r.value); i >= 0 {
			f.models = slices.Delete(f.models, i, i+1)
			if f.def == r.value {
				f.def = ""
			}
		} else {
			f.models = append(f.models, r.value)
		}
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

// formType edits the name or the pattern row; ⏎ on the pattern row ticks what was typed.
func (m menuModel) formType(k tea.KeyPressMsg, kind string) (tea.Model, tea.Cmd) {
	f := &m.bui.form
	field := &f.name
	if kind == "pattern" {
		field = &f.typed
	}
	switch k.String() {
	case "backspace":
		if r := []rune(*field); len(r) > 0 {
			*field = string(r[:len(r)-1])
		}
	case "enter":
		if kind == "name" {
			f.sel++
			return m, nil
		}
		p := strings.TrimSpace(f.typed)
		if err := checkModelPattern(p); err != nil {
			m.bui.note = err.Error()
			return m, nil
		}
		if !slices.Contains(f.models, p) {
			f.models = append(f.models, p)
		}
		f.typed = ""
	default:
		if k.Text != "" && len([]rune(*field)) < 120 {
			*field += k.Text
		}
	}
	return m, nil
}

// saveForm saves through the command's own function and goes where the form was opened from: the
// confirmation for the session B was pressed on, else the list.
func (m menuModel) saveForm() (tea.Model, tea.Cmd) {
	f := m.bui.form
	name := strings.TrimSpace(f.name)
	flags := map[string]string{"--engines": strings.Join(f.engines, ","), "--models": strings.Join(f.models, ","), "--default-model": f.def, "--mcp": mcpFlag(f.mcp)}
	var err error
	printed := ""
	if f.edit != nil {
		flags["--name"] = name
		printed, err = m.act.bound.edit(*f.edit, flags)
	} else {
		err = m.act.bound.create(name, flags)
	}
	if err != nil {
		m.bui.note = firstLineOf(err.Error())
		return m, nil
	}
	m.bui.groups = m.act.bound.groups()
	rulesChanged := f.edit != nil && (boundaryGroup{Engines: f.engines, Models: f.models, DefaultModel: f.def, MCP: f.mcp}).rulesHash() != f.edit.rulesHash()
	if nm, ok := m.foldersAfterSave(f, name, rulesChanged); ok {
		return nm, nil
	}
	if warn := uncoveredIn(printed); warn != "" { // what `ptln boundary edit` warns of, on screen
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
