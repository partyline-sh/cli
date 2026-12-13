package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// What the keys on a session in a boundary's screen do (tmux_menu_bound_detail.go): each says what
// it will do, and it is done only on y (tmux_menu_confirm.go). sure is that y.

// detailRestart is r on a session: said, then done on y.
func (m menuModel) detailRestart(it tmuxMenuItem, g boundaryGroup, sure bool) (tea.Model, tea.Cmd) {
	p := boundaryRestartOnePlan(it, g)
	switch {
	case p.refuse != "":
		m.bui.note = "tab " + rowRef(it) + " is not restarted: " + p.refuse
		return m, nil
	case !sure:
		m.bui.armed = "r"
		m.keys.arm()
		m.bui.note = "y restarts " + rowRef(it) + ": " + p.steps[0].why
		if it.status == "active" {
			m.bui.note += " (" + workingNow + ": the restart ends its turn)"
		}
		return m, nil
	}
	m.bui.busy = true
	acts := m.act.bound
	return m, func() tea.Msg {
		res, _ := acts.restartOneNow(it.paneID, g, p)
		return boundDone{note: res.Note, groups: acts.groups(), items: acts.reload()}
	}
}

// detailClose is x on a session: why it is in the boundary and what else would take it out, then
// on y it is closed.
func (m menuModel) detailClose(it tmuxMenuItem, g boundaryGroup, sure bool) (tea.Model, tea.Cmd) {
	if !sure {
		folder, why, frees := boundaryWhyIn(it, g, m.items)
		m.bui.armed = "x"
		m.keys.arm()
		m.bui.note = "y closes " + rowRef(it) + ". " + capitalize(why) + "; f takes " + tildeHome(folder) + " out instead (frees " + freesText(frees) + ")"
		return m, nil
	}
	m.bui.busy = true
	acts, p := m.act.bound, boundaryClosePlan(it)
	return m, func() tea.Msg {
		res := acts.closeNow(it.paneID, p)
		return boundDone{note: res.Note, groups: acts.groups(), items: acts.reload()}
	}
}

// detailFolderOut is f on a session: its folder out of the boundary, on y.
func (m menuModel) detailFolderOut(it tmuxMenuItem, g boundaryGroup, sure bool) (tea.Model, tea.Cmd) {
	folder, _, frees := boundaryWhyIn(it, g, m.items)
	if !sure {
		m.bui.armed = "f"
		m.keys.arm()
		m.bui.note = "y takes " + tildeHome(folder) + " out of " + g.title() + ": its marker goes, and nothing restricts " + freesText(frees) + " any more"
		if len(g.Folders) == 1 {
			m.bui.note += ". It is the last folder, so the boundary goes with it"
		}
		return m, nil
	}
	return m.boundChange(func() (string, error) { return m.act.bound.rmFolder(folder) })
}

// boundChange runs a removal and goes back to the list with what it said.
func (m menuModel) boundChange(do func() (string, error)) (tea.Model, tea.Cmd) {
	out, err := do()
	if err != nil && out == "" {
		m.bui.note = firstLineOf(err.Error())
		return m, nil
	}
	note := firstLineOf(out) // removed from the file; err, if any, is what was left after it
	if err != nil {
		note += ". " + firstLineOf(err.Error())
	}
	m.bui.groups = m.act.bound.groups()
	return m.closeBound(note), nil
}

// titleRight is a screen's title with text at the right of its row.
func (m menuModel) titleRight(title, right string) string {
	w := max(m.w-3, 30) - 2
	gap := w - ansix.StringWidth(title) - ansix.StringWidth(right)
	if gap < 2 {
		return title
	}
	return title + strings.Repeat(" ", gap) + right
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
