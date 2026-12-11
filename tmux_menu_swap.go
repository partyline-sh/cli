package main

// swapItems replaces the rows and keeps every selection on the row it was on.
func (m menuModel) swapItems(items []tmuxMenuItem) menuModel {
	id := func(i int) string {
		if i < 0 || i >= len(m.items) {
			return ""
		}
		return menuIdentity(m.items[i])
	}
	sel, sessionSel, commandSel := id(m.sel), id(m.sessionSel), id(m.commandSel)
	for i, it := range items { // what the scan last said stays on the rows until it says again
		for _, old := range m.items {
			if it.paneID != "" && it.paneID == old.paneID {
				// Its state, and nothing the last scan named: what a row may name is the scan's to
				// say again (a folder may have joined a boundary since).
				items[i].status, items[i].elapsed, items[i].since, items[i].observed = old.status, old.elapsed, old.since, old.observed
				items[i].subs, items[i].bound, items[i].boundNote, items[i].stale, items[i].staleFor = genericSubs(old.subs), old.bound, old.boundNote, old.stale, old.staleFor
			}
		}
	}
	m.items, m.armed = items, -1
	find := func(want string) int {
		for i, it := range m.items {
			if want != "" && menuIdentity(it) == want {
				return i
			}
		}
		return -1
	}
	m.sel, m.sessionSel, m.commandSel = find(sel), find(sessionSel), find(commandSel)
	m = m.regroup()
	if m.sel < 0 {
		if rows := m.tabItems(m.tab); len(rows) > 0 {
			m.sel = rows[0]
		}
	}
	return m
}
