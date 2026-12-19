package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// n on a boundary: a new session in one of its folders, on an engine and a model it allows. Only
// what the boundary lists is offered; a model is offered when it is a pattern with no * in it,
// the default model, or one the engine lists on this machine that a pattern matches. The session
// is started once the menu has closed, through `ptln new`'s own path (menuStartIn), where the
// launch check asks the boundary again.

type boundStart struct {
	col                   int // 0 folder, 1 engine, 2 model
	folder, engine, model int
	offers                map[string][]string
}

// startOpencodeModel stands for opencode's own choice: in a boundary it starts on the model its
// project's opencode.json names, and partyline passes none.
const startOpencodeModel = "the model its opencode.json names"

func (m menuModel) openNew(back boundScreen) (menuModel, tea.Cmd) {
	g, _ := m.groupByKey(m.bui.group)
	m.bui.screen, m.bui.back = bsNew, back
	m.bui.start = boundStart{offers: map[string][]string{}}
	var cmds []tea.Cmd
	for _, e := range g.engineChoices() {
		if e != "opencode" {
			cmds = append(cmds, m.askModels(e))
		}
	}
	return m, tea.Batch(cmds...)
}

// startModels is what the model column offers for engine.
func startModels(g boundaryGroup, engine string, listed []string) []string {
	return boundaryOffers(g.rules(boundaryFolder{Path: "/"}), engine, listed)
}

// boundaryOffers is the models a boundary with these rules offers a new session on engine, given
// what the engine listed: the task form offers the same (tmux_menu_dispatch_opts.go).
func boundaryOffers(rules boundary, engine string, listed []string) []string {
	if engine == "opencode" {
		return []string{startOpencodeModel}
	}
	var out []string
	if rules.ModelsMode == policyAny && rules.DefaultModel == "" {
		out = append(out, "")
	}
	add := func(m string) {
		if m != "" && !strings.Contains(m, "*") && rules.allowsModel(m) && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	add(rules.DefaultModel)
	for _, p := range rules.Models {
		add(p)
	}
	for _, m := range listed {
		add(m)
	}
	return out
}

func (m menuModel) newColumns() (g boundaryGroup, folders, engines, models []string) {
	g, _ = m.groupByKey(m.bui.group)
	for _, f := range g.Folders {
		folders = append(folders, f.Path)
	}
	engines = g.engineChoices()
	if s := m.bui.start; s.engine < len(engines) {
		models = startModels(g, engines[s.engine], s.offers[engines[s.engine]])
	}
	return g, folders, engines, models
}

func (m menuModel) newView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, folders, engines, models := m.newColumns()
	s := m.bui.start
	body := []string{st.muted("Only what the boundary allows is offered."), ""}
	focus := 0
	column := func(i int, name string, opts []string, at int, empty string) {
		if i == s.col {
			focus = len(body)
		}
		body = append(body, cursorLine(st, i == s.col, st.muted(name)))
		for j, o := range opts {
			if j == at {
				body = append(body, "      "+st.text("● "+startModelLabel(g, o)))
			} else {
				body = append(body, "      "+st.muted("○ "+startModelLabel(g, o)))
			}
		}
		if len(opts) == 0 {
			body = append(body, "      "+st.fg(st.th.Warning).Render(empty))
		}
		body = append(body, "")
	}
	column(0, "Folder", folders, s.folder, "none yet: put a session in this boundary with "+menuBoundaryKey+" on its row, or `ptln boundary add <dir> --to "+quoteArg(g.Name)+"`")
	column(1, "Engine", engines, s.engine, "the boundary allows no engine")
	engine := ""
	if s.engine < len(engines) {
		engine = engines[s.engine]
	}
	column(2, "Model", models, s.model, "nothing to offer: the boundary lists only patterns, and "+engine+" lists no model on this machine that one matches. Start it with `ptln new "+engine+" <dir> --model <id>`")
	return m.boundFrame("New session in  "+m.lockGlyph()+g.title(), body, focus, "tab next column", "↑↓ choose", "⏎ start")
}

func (m menuModel) newKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	_, folders, engines, models := m.newColumns()
	s := &m.bui.start
	step := func(at *int, n, by int) {
		if n > 0 {
			*at = (*at + by + n) % n
		}
	}
	switch k.String() {
	case "esc":
		if m.bui.back == bsDetail {
			m.bui.screen, m.bui.sel = bsDetail, 0
			return m, nil
		}
		return m.closeBound(""), nil
	case "tab", "right":
		s.col = (s.col + 1) % 3
	case "shift+tab", "left":
		s.col = (s.col + 2) % 3
	case "up", "down":
		by := 1
		if k.String() == "up" {
			by = -1
		}
		switch s.col {
		case 0:
			step(&s.folder, len(folders), by)
		case 1:
			step(&s.engine, len(engines), by)
			s.model = 0
		default:
			step(&s.model, len(models), by)
		}
	case "enter":
		if len(folders) == 0 || len(engines) == 0 || len(models) == 0 {
			m.bui.note = "nothing to start: each column needs a choice"
			return m, nil
		}
		dir, engine, model := folders[s.folder], engines[s.engine], models[s.model]
		if model == startOpencodeModel {
			model = ""
		}
		start := m.act.bound.start
		m.after = func() error { return start(dir, engine, model) }
		return m, tea.Quit
	}
	return m, nil
}
