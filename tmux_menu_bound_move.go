package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// m on a boundary: move a session in. The sessions in no boundary are listed, each with whether
// the boundary allows it as it runs now (boundaryAllowsRow) or why not; ⏎ shows what moving it in
// restarts and closes (the confirmation B shows, tmux_menu_bound_confirm.go) before anything
// changes.

// movable is the sessions m offers: open, an engine, in no boundary.
func movable(items []tmuxMenuItem) []tmuxMenuItem {
	var out []tmuxMenuItem
	for _, it := range items {
		if it.paneID != "" && it.engine != "" && !plainShell([]string{it.engine}) && !it.bound.in {
			out = append(out, it)
		}
	}
	return out
}

// openMove opens the picker on g; back is where esc returns.
func (m menuModel) openMove(g boundaryGroup, back boundScreen) menuModel {
	m.bui.group, m.bui.screen, m.bui.back, m.bui.sel = g.key(), bsMove, back, 0
	return m
}

func (m menuModel) moveView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, _ := m.groupByKey(m.bui.group)
	rows := movable(m.items)
	body := []string{st.muted("Its folder joins " + g.title() + ", with every session in it. They restart on the same conversation and model."), ""}
	focus := 0
	for i, it := range rows {
		model := it.model
		if model == "" {
			model = it.launchModel
		}
		verdict := st.fg(st.th.Success).Render("✓ can run there")
		if _, why := boundaryAllowsRow(g, it); why != "" {
			verdict = st.fg(st.th.Danger).Render("✗ " + shortWhy(why, g))
		}
		title := menuCell(strings.TrimSpace(it.label), 16)
		if i == m.bui.sel {
			focus = len(body)
			title = st.text(title)
		} else {
			title = st.muted(title)
		}
		line := st.fg(st.th.Warning).Render(menuCell(it.num, 3)) + " " + title + " " + st.muted(menuCell(tildeHome(it.dir), 18)) + " " +
			st.muted(menuCell(menuEngine(it)+" · "+orDash(model), 30)) + " " + verdict
		body = append(body, cursorLine(st, i == m.bui.sel, line))
	}
	if len(rows) == 0 {
		body = append(body, "  "+st.muted("every open session is in a boundary already"))
	}
	body = append(body, "", st.muted("⏎ shows what restarts and what closes before anything changes."))
	return m.boundFrame("Move a session into  "+m.lockGlyph()+g.title(), body, focus, "↑↓ move", "⏎ choose")
}

// shortWhy is why a session is not allowed, without the boundary's name the screen already shows.
func shortWhy(why string, g boundaryGroup) string {
	why = strings.TrimSuffix(why, " in "+g.title())
	return strings.Replace(why, " on "+g.title()+"'s model list", " on the list", 1)
}

func (m menuModel) moveKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	rows := movable(m.items)
	n := len(rows)
	switch k.String() {
	case "esc":
		if m.bui.back == bsDetail {
			m.bui.screen, m.bui.sel = bsDetail, 0
			return m, nil
		}
		return m.closeBound(""), nil
	case "up":
		if n > 0 {
			m.bui.sel = (m.bui.sel + n - 1) % n
		}
	case "down":
		if n > 0 {
			m.bui.sel = (m.bui.sel + 1) % n
		}
	case "enter":
		if m.bui.sel >= n {
			return m, nil
		}
		g, _ := m.groupByKey(m.bui.group)
		m.bui.sess = rows[m.bui.sel]
		m = m.openConfirm(g)
		m.bui.back = bsMove
		return m, nil
	}
	return m, nil
}
