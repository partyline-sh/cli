package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The keys the Sessions list takes for the boundaries (tmux_menu_bound.go).

// boundListKey takes a key on the Sessions list: B on a session, ⇧A anywhere, and ⏎, n and e on
// a boundary's row. taken false hands the key back to the list.
func (m menuModel) boundListKey(k tea.KeyPressMsg) (menuModel, tea.Cmd, bool) {
	if m.act.bound == nil || m.tab != 0 || m.filtering {
		return m, nil, false
	}
	var it tmuxMenuItem
	if m.sel >= 0 && m.sel < len(m.items) {
		it = m.items[m.sel]
	}
	switch {
	case k.Text == menuNewBoundaryKey:
		m.bui = menuBoundUI{groups: m.bui.groups}
		m, cmd := m.openForm(nil, bsNone)
		return m, cmd, true
	case k.Text == menuBoundaryKey && it.paneID != "":
		if it.bound.in && it.bound.path == "" {
			m.note = "whether this session is in a boundary could not be read; `ptln boundary ls` says why"
			return m, nil, true
		}
		if it.bound.in {
			m.note = "already in " + it.bound.label + ". A session is not taken out: remove its folder from the boundary on the boundary's screen (⏎ on its row, then x)"
			return m, nil, true
		}
		m.bui = menuBoundUI{groups: m.bui.groups, screen: bsPicker, sess: it}
		return m, nil, true
	case it.head == nil:
		return m, nil, false
	case k.String() == "enter":
		m.bui = menuBoundUI{groups: m.bui.groups, screen: bsDetail, group: it.head.key}
		return m, nil, true
	case k.Text == "n":
		m.bui = menuBoundUI{groups: m.bui.groups, group: it.head.key}
		m, cmd := m.openNew(bsNone)
		return m, cmd, true
	case k.Text == "e":
		g, _ := m.groupByKey(it.head.key)
		m.bui = menuBoundUI{groups: m.bui.groups, group: it.head.key}
		m, cmd := m.openForm(&g, bsNone)
		return m, cmd, true
	case k.Text == "r" || menuActsOnSession(m.items, k.Text):
		// The commands that act on "the highlighted session" would act on the session last
		// previewed, which is not this row.
		m.armed, m.note = -1, "this is a boundary's row: select a session for that"
		return m, nil, true
	}
	return m, nil, false
}

// menuActsOnSession: key is the hotkey of a command that acts on the highlighted session.
func menuActsOnSession(items []tmuxMenuItem, key string) bool {
	for _, it := range items {
		if key == "" || it.paneID != "" || it.key != key && it.alt != key {
			continue
		}
		run := strings.Join(it.run, " ")
		return it.target == 'p' || it.target == 'w' || it.merge || it.brk || strings.Contains(run, "--session-popup w") || strings.Contains(run, "--session-popup g")
	}
	return false
}
