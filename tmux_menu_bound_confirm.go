package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// B on a session: pick the boundary its folder joins, then confirm what that does to every open
// session. On ⏎ (or l) the folder is declared with `boundary add <dir> --to <name>`'s own
// function, the sessions in it are restarted on their conversation or closed, and the sessions
// elsewhere are restarted for the read block now (⏎) or left marked "restart to block" (l).

func (m menuModel) pickerView() tea.View {
	st := gateStyle{m.motion.theme()}
	s := m.bui.sess
	body := []string{st.muted("Its folder " + tildeHome(s.dir) + " joins the boundary, with every session in it."), ""}
	for i, g := range m.bui.groups {
		line := m.lockGlyph() + menuCell(g.title(), 16) + " " + st.muted(policyText(g.EnginesMode, g.Engines, "engine")+" · "+policyText(g.ModelsMode, shortModels(g.Models), "model")) + "   "
		if _, why := boundaryAllowsRow(g, s); why != "" {
			line += st.fg(st.th.Warning).Render("✕ " + why)
		} else {
			line += st.fg(st.th.Success).Render("✓ this session can run there")
		}
		body = append(body, cursorLine(st, i == m.bui.sel, line))
	}
	body = append(body, cursorLine(st, m.bui.sel == len(m.bui.groups), "+ New boundary…"))
	return m.boundFrame("Put  "+oneRow(chatSafe(strings.TrimSpace(s.label)))+"  in a boundary", body, m.bui.sel+2, "↑↓ move", "⏎ choose")
}

func (m menuModel) pickerKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	n := len(m.bui.groups) + 1
	switch k.String() {
	case "up":
		m.bui.sel = (m.bui.sel + n - 1) % n
	case "down", "tab":
		m.bui.sel = (m.bui.sel + 1) % n
	case "esc":
		return m.closeBound(""), nil
	case "enter":
		if m.bui.sel == len(m.bui.groups) {
			return m.openForm(nil, bsPicker)
		}
		return m.openConfirm(m.bui.groups[m.bui.sel]), nil
	}
	return m, nil
}

// openConfirm works out the plan for the chosen session and g.
func (m menuModel) openConfirm(g boundaryGroup) menuModel {
	m.bui.group, m.bui.screen = g.key(), bsConfirm
	m.bui.plan = m.act.bound.planFor(m.bui.sess, g, m.items)
	m.keys.arm() // the screen is the prompt: y does it, once it has been up (tmux_menu_confirm.go)
	return m
}

func (m menuModel) confirmView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, _ := m.groupByKey(m.bui.group)
	p := m.bui.plan
	title := "Put  " + oneRow(chatSafe(strings.TrimSpace(m.bui.sess.label))) + "  in  " + m.lockGlyph() + g.title() + " ?"
	if m.bui.sess.paneID == "" {
		title = "Add  " + tildeHome(p.folder) + "  to  " + m.lockGlyph() + g.title() + " ?"
	}
	if p.refuse != "" {
		body := []string{st.fg(st.th.Warning).Render("Not possible: " + p.refuse + "."), "",
			st.muted("A session is never switched to another engine or model for you."),
			st.muted("Edit the boundary to allow it (e on its row), or start a new session in it (n on its row).")}
		return m.boundFrame(title, body, 0)
	}
	body := []string{"This puts the folder " + st.text(tildeHome(p.folder)) + " in the boundary.", ""}
	body = append(body, planLines(st, p, "in this folder", "everywhere else, so they can no longer read this folder")...)
	body = append(body, "", st.muted("Off in this folder from now on: "+boundaryOffShort+"."),
		st.muted("A session is not taken back out. To undo, take the folder out again (f on one of its sessions)."))
	return m.boundFrame(title, body, 0, menuConfirmKey+" do it", "l do it, restart the others later")
}

// planLines lists a plan's steps: those in the folder (or the boundary) under one heading, those
// elsewhere under the other, each with what is done to it and why.
func planLines(st gateStyle, p boundPlan, here, elsewhere string) []string {
	var in, out []string
	for _, s := range p.steps {
		label, tint := "restart", st.th.Success
		switch s.kind {
		case stepClose:
			label, tint = "close", st.th.Warning
		case stepKeep, stepStale:
			label, tint = "leave", st.th.Warning
		case stepNote:
			label, tint = "note", st.th.Warning
		case stepBlock:
			tint = st.th.Text
		}
		line := "  " + st.fg(tint).Render(menuCell(label, 8)) + menuCell(s.it.num, 3) + " " + menuCell(strings.TrimSpace(s.it.label), 22) + " " + st.muted(s.why)
		if s.it.status == "active" && (s.kind == stepRestart || s.kind == stepClose || s.kind == stepBlock) {
			line += "  " + st.fg(st.th.Warning).Render(workingNow) // the restart or close ends its turn
		}
		if _, where := stepAction(s.kind); where == "folder" {
			in = append(in, line)
		} else {
			out = append(out, line)
		}
	}
	var body []string
	if len(in) > 0 {
		body = append(body, st.section(here))
		body = append(body, in...)
	}
	if len(out) > 0 {
		if len(body) > 0 {
			body = append(body, "")
		}
		body = append(body, st.section(elsewhere))
		body = append(body, out...)
	}
	return body
}

func (m menuModel) confirmKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case k.String() == "esc":
		if m.bui.back == bsMove || m.bui.back == bsPicker {
			m.bui.screen, m.bui.plan = m.bui.back, boundPlan{}
			return m, nil
		}
		return m.closeBound(""), nil
	case m.bui.plan.refuse != "":
		return m, nil
	case m.keys.confirms(k, menuConfirmKey, "l"):
		m.bui.busy = true
		return m, m.recheckPlan(k.Text == "l")
	case k.Text == menuConfirmKey || k.Text == "l":
		m.bui.note = tooSoon
	}
	return m, nil
}

// boundaryOffShort is what is off in a folder once it joins a boundary, in a few words: the menu's
// confirmation and the web page say it (boundaryOffList says each in full).
const boundaryOffShort = "memory, chat, phone, loops, jobs"
