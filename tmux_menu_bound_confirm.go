package main

import (
	"fmt"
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
		line := m.lockGlyph() + menuCell(g.title(), 16) + " " + st.muted(noneOr(g.Engines)+" · "+noneOr(shortModels(g.Models))) + "   "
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
	return m
}

func (m menuModel) confirmView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, _ := m.groupByKey(m.bui.group)
	p := m.bui.plan
	title := "Put  " + oneRow(chatSafe(strings.TrimSpace(m.bui.sess.label))) + "  in  " + m.lockGlyph() + g.title() + " ?"
	if p.refuse != "" {
		body := []string{st.fg(st.th.Warning).Render("Not possible: " + p.refuse + "."), "",
			st.muted("A session is never switched to another engine or model for you."),
			st.muted("Edit the boundary to allow it (e on its row), or start a new session in it (n on its row).")}
		return m.boundFrame(title, body, 0)
	}
	body := []string{"This puts the folder " + st.text(tildeHome(p.folder)) + " in the boundary.", "", st.section("in this folder")}
	var elsewhere []string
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
		if s.kind == stepRestart || s.kind == stepKeep || s.kind == stepClose {
			body = append(body, line)
		} else {
			elsewhere = append(elsewhere, line)
		}
	}
	if len(elsewhere) > 0 {
		body = append(body, "", st.section("everywhere else, so they can no longer read this folder"))
		body = append(body, elsewhere...)
	}
	body = append(body, "", st.muted("Off in this folder from now on: memory, chat, phone, loops, jobs."),
		st.muted("A session is not taken back out. To undo, remove the folder from the boundary (its screen, x)."))
	return m.boundFrame(title, body, 0, "⏎ do it", "l do it, restart the others later")
}

func (m menuModel) confirmKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case k.String() == "esc":
		return m.closeBound(""), nil
	case m.bui.plan.refuse != "":
		return m, nil
	case k.String() == "enter" || k.Text == "l":
		m.bui.busy = true
		return m, m.recheckPlan(k.Text == "l")
	}
	return m, nil
}

// runPlan declares the folder, then restarts, closes and restarts again as the plan says. A step
// that fails is named in the result; the declaration is never undone for it. Each restart and
// close first checks that the pane still runs the session the plan was made for (menuSameSession).
func runPlan(acts *menuBoundActs, g boundaryGroup, p boundPlan, later bool) tea.Msg {
	if _, err := acts.declare(p.folder, g); err != nil {
		return boundDone{note: "nothing changed: " + firstLineOf(err.Error()), groups: acts.groups()}
	}
	var restarted, closed, blocked, waiting int
	var failed []string
	fail := func(s boundStep, err error) {
		failed = append(failed, "tab "+s.it.num+": "+firstLineOf(err.Error()))
	}
	for _, s := range p.steps {
		switch {
		case s.kind == stepRestart || s.kind == stepBlock && !later:
			if err := acts.restart(s.it, s.model); err != nil {
				fail(s, err)
			} else if s.kind == stepRestart {
				restarted++
			} else {
				blocked++
			}
		case s.kind == stepClose:
			if err := acts.close(s.it); err != nil {
				fail(s, err)
			} else {
				closed++
			}
		case s.kind == stepBlock || s.kind == stepStale:
			waiting++
		}
	}
	note := fmt.Sprintf("%s is now in %s. %d restarted, %d closed", tildeHome(p.folder), g.title(), restarted, closed)
	if blocked > 0 {
		note += fmt.Sprintf(", %d elsewhere restarted", blocked)
	}
	if waiting > 0 {
		note += fmt.Sprintf(", %d elsewhere still need a restart (the boundary's screen, R)", waiting)
	}
	if len(failed) > 0 {
		note += ". Not done: " + strings.Join(failed, "; ")
	}
	return boundDone{note: note + ".", groups: acts.groups(), items: acts.reload()}
}
