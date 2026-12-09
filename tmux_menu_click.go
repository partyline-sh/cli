package main

import (
	tea "charm.land/bubbletea/v2"
)

// Clicks on Sessions: a session's row selects it (as moving onto it does), the line of
// handed-off work under a row opens or closes it, and the new-task box opens its form, which then
// takes every click (tmux_menu_dispatch_fields.go). The mouse is
// asked for only while a session on the list has handed-off work to open: asking for it stops the
// terminal's own text selection in the menu, so a list with none is left as it always was.

// tabView is the model as View draws a tab: m.items, m.sel and m.armed are the tab's own. all is
// every row, and indices each tab row's place in it.
func (m menuModel) tabView() (menuModel, []tmuxMenuItem, []int) {
	all := m.items
	indices := m.tabItems(m.tab)
	m.items = nil
	selection, armed := -1, -1
	for j, i := range indices {
		m.items = append(m.items, all[i])
		if i == m.sel {
			selection = j
		}
		if i == m.armed {
			armed = j
		}
	}
	m.sel, m.armed = selection, armed
	return m, all, indices
}

// clickable: the list is showing, with handed-off work on it.
func (m menuModel) clickable() bool {
	if m.tab != 0 || m.bui.screen != bsNone || m.renaming {
		return false
	}
	for _, it := range m.items {
		if len(it.working()) > 0 {
			return true
		}
	}
	return false
}

func (m menuModel) click(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	// As any key but its own does, and first: x, a click, x must not close a session, whatever
	// the click was on.
	m.armed, m.note = -1, ""
	if !m.clickable() || msg.Button != tea.MouseLeft {
		return m, nil
	}
	if m.disp.focus {
		return m.widgetClick(msg)
	}
	tm, all, indices := m.tabView()
	st := gateStyle{m.motion.theme()}
	w := max(m.w-3, 30)
	header := m.chrome.header(st, screenSessions, w-1, m.h, menuWaiting(all))
	lay, boxRows := tm.bodyLayout(st, all, w, m.h-len(header))
	if y := msg.Y - (m.h - 3 - boxRows); boxRows > 0 && y >= 0 && y < boxRows {
		return m.widgetOpen()
	}
	if m.filtering {
		return m, nil
	}
	line := msg.Y - len(header)
	if line < 0 || line >= len(lay.hits) || lay.hits[line].row < 0 {
		return m, nil
	}
	i := indices[lay.hits[line].row]
	if lay.hits[line].subs {
		m, _ = m.toggleSubs(i, 0)
		return m, nil
	}
	if m.items[i].sep {
		return m, nil
	}
	m.sel, m.sessionSel, m.armed = i, i, -1
	if m.act.focus != nil && m.items[i].paneID != "" {
		m.act.focus(m.items[i].paneID)
	}
	return m, nil
}
