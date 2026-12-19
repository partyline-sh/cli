package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// D, the Boundaries screen: every boundary with its status (boundarySummaryOf), the sessions in
// none, and what is off in every boundary. It is the menu's own program opened on this screen
// (`ptln tmux --menu-tui --boundaries`), so its screens are the boundary screens the Sessions list
// opens, with this list as their home: what they finish returns here.

// menuBoundariesArg opens the menu on the Boundaries screen.
const menuBoundariesArg = "--boundaries"

// openHome opens the Boundaries screen.
func (m menuModel) openHome() menuModel {
	m.bui = menuBoundUI{groups: m.bui.groups, home: bsList, screen: bsList}
	return m
}

// homeScreen is the tab the header highlights.
func (m menuModel) homeScreen() screenID {
	if m.bui.home == bsList {
		return screenBoundaries
	}
	return screenSessions
}

// summaryNow is the summary of what the menu holds, worked out without reading anything.
func (m menuModel) summaryNow() boundarySummary {
	return boundarySummaryOf(m.bui.groups, m.items, nil)
}

// statusTint is a status's colour.
func statusTint(st gateStyle, status string) string {
	switch status {
	case boundaryOK:
		return st.th.Success
	case boundaryRestart, boundaryUnknown:
		return st.th.Warning
	}
	return st.th.Danger
}

// statusWord is a boundary's status as its row says it.
func statusWord(b boundaryInfo) string {
	switch b.Status {
	case boundaryRestart:
		return fmt.Sprintf("restart %d", b.ToRestart)
	case boundaryUnknown:
		return "unknown · restart to check"
	}
	return b.Status
}

// foldersCell is a boundary's first folder and how many more.
func foldersCell(b boundaryInfo) string {
	switch len(b.Folders) {
	case 0:
		return "no folder yet"
	case 1:
		return tildeHome(b.Folders[0])
	}
	return fmt.Sprintf("%s +%d", tildeHome(b.Folders[0]), len(b.Folders)-1)
}

func (m menuModel) listView() tea.View {
	st := gateStyle{m.motion.theme()}
	sum := m.summaryNow()
	w := max(m.w-3, 30) - 2
	restart, blocked := 0, 0
	nameW := 8
	for _, b := range sum.Boundaries {
		nameW = max(nameW, min(runewidth.StringWidth(oneRow(chatSafe(b.Name))), 16))
		switch b.Status {
		case boundaryRestart, boundaryUnknown:
			restart++
		case boundaryBlocked:
			blocked++
		}
	}
	var right []string
	if restart > 0 {
		right = append(right, st.fg(st.th.Warning).Render(fmt.Sprintf("%d %s", restart, plural(restart, "needs a restart", "need a restart"))))
	}
	if blocked > 0 {
		right = append(right, st.fg(st.th.Danger).Render(fmt.Sprintf("%d blocked", blocked)))
	}
	head := st.section("boundaries") + "  " + st.muted(fmt.Sprint(len(sum.Boundaries)))
	if r := strings.Join(right, st.muted(" · ")); r != "" {
		head += strings.Repeat(" ", max(w-ansix.StringWidth(head)-ansix.StringWidth(r), 2)) + r
	}
	body := []string{head, ""}
	focus := 0
	for i, b := range sum.Boundaries {
		if i == m.bui.sel {
			focus = len(body)
		}
		line := m.lockGlyph() + st.text(menuCell(b.Name, nameW)) + "  " + st.muted(menuCell(foldersCell(b), 22)) + "  " +
			st.muted(menuCell(policyText(b.EnginesMode, b.Engines, "engine")+" · "+policyText(b.ModelsMode, shortModels(b.Models), "model"), 34)) + "  " +
			st.muted(menuCell(fmt.Sprintf("%d %s", len(b.Sessions), plural(len(b.Sessions), "session", "sessions")), 11)) + "  " +
			st.fg(statusTint(st, b.Status)).Render(statusWord(b))
		body = append(body, cursorLine(st, i == m.bui.sel, line))
		if b.Status == boundaryBlocked {
			body = append(body, "     "+strings.Repeat(" ", nameW+2)+st.muted(b.Why))
		}
	}
	if m.bui.sel == len(sum.Boundaries) {
		focus = len(body)
	}
	body = append(body, cursorLine(st, m.bui.sel == len(sum.Boundaries), st.fg(st.th.Focus).Render("+")+" New boundary…"), "")
	body = append(body, st.section("not in a boundary")+"  "+st.muted(fmt.Sprint(len(sum.Outside))))
	for _, s := range sum.Outside {
		body = append(body, "  "+st.fg(st.th.Warning).Render(menuCell(s.Tab, 3))+" "+menuCell(s.Title, 18)+" "+st.muted(menuCell(tildeHome(s.Folder), 20))+" "+
			menuCell(s.Engine, 9)+" "+menuCell(s.Model, 20)+" "+st.fg(st.th.Warning).Render(s.Note))
	}
	if len(sum.Outside) == 0 {
		body = append(body, "  "+st.muted("none"))
	}
	body = append(body, "", st.muted("OFF IN EVERY BOUNDARY  memory · chat · phone · loops · jobs · the dispute service · Slack"))
	hints := []string{"↑↓ move", "⏎ open", "e edit rules", "m move a session in", "n new session in it", shiftKey(menuNewBoundaryKey) + " new boundary", shiftKey("R") + " restart waiting"}
	if m.bui.sel >= len(sum.Boundaries) {
		hints = []string{"↑↓ move", "⏎ new boundary"}
	}
	return m.boundFrame("", body, focus, hints...)
}

func (m menuModel) listKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if quit, taken := m.chrome.switchKey(screenBoundaries, k.String()); taken {
		if quit {
			return m.back()
		}
		return m, nil
	}
	if cmd, taken := m.chrome.webKey(k.String()); taken {
		return m, cmd
	}
	n := len(m.bui.groups)
	var g boundaryGroup
	on := m.bui.sel < n
	if on {
		g = m.bui.groups[m.bui.sel]
		m.bui.group = g.key()
	}
	switch {
	case k.String() == "esc" || k.String() == "ctrl+c" || k.String() == "ctrl+\\":
		return m.back()
	case k.String() == "up":
		m.bui.sel = (m.bui.sel + n) % (n + 1)
	case k.String() == "down":
		m.bui.sel = (m.bui.sel + 1) % (n + 1)
	case k.Text == menuNewBoundaryKey || k.String() == "enter" && !on:
		return m.openForm(nil, bsList)
	case !on:
	case k.String() == "enter":
		m.bui.screen, m.bui.back, m.bui.sel = bsDetail, bsList, 0
	case k.Text == "e":
		return m.openForm(&g, bsList)
	case k.Text == "m":
		return m.openMove(g, bsList), nil
	case k.Text == "n":
		return m.openNew(bsList)
	case k.Text == "R":
		return m.openRestart(g, bsList), nil
	}
	return m, nil
}
