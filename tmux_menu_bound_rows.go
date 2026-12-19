package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// The Sessions list with boundaries declared: each boundary's row, then the sessions in it, then
// any session whose boundary could not be read under "boundary unknown", then the rest under
// "no boundary". A boundary's row is selectable (⏎ opens it, n starts a session in
// it, e edits it). With no boundary declared nothing here adds a row, and the list is as it was.
//
// Which boundary a session is in comes with the session scan (boundaryMark.group, off the paint
// path); until it arrives a session is placed by its folder alone, which needs no git.

// boundHead is a boundary's row.
type boundHead struct {
	enginesMode, modelsMode policyMode
	key, title              string
	engines, models         []string
	folders, count          int
}

// groupOfRow is the boundary key a session row is under, "" for none.
func groupOfRow(it tmuxMenuItem, list []boundary) string {
	if it.bound.in {
		return it.bound.group
	}
	if it.dir == "" {
		return ""
	}
	at := resolveDir(it.dir)
	for _, b := range list {
		if at == b.Path || pathUnder(at, b.Path) {
			return b.Group
		}
	}
	return ""
}

// menuGroupRows puts items in boundary order. Rows it added before are dropped first, so it can
// be applied again whenever the sessions' marks change.
func menuGroupRows(items []tmuxMenuItem, groups []boundaryGroup) []tmuxMenuItem {
	var sessions, commands []tmuxMenuItem
	for _, it := range items {
		switch {
		case it.onSessions:
		case it.paneID != "":
			sessions = append(sessions, it)
		default:
			commands = append(commands, it)
		}
	}
	if len(groups) == 0 {
		return append(sessions, commands...)
	}
	list := flattenGroups(groups)
	known := map[string]bool{}
	for _, g := range groups {
		known[g.key()] = true
	}
	under := map[string][]tmuxMenuItem{}
	var rest, unknown []tmuxMenuItem
	for _, it := range sessions {
		if it.bound.in && it.bound.path == "" { // its membership could not be read
			unknown = append(unknown, it)
		} else if key := groupOfRow(it, list); known[key] {
			under[key] = append(under[key], it)
		} else {
			rest = append(rest, it)
		}
	}
	var out []tmuxMenuItem
	for _, g := range groups {
		head := &boundHead{enginesMode: g.EnginesMode, modelsMode: g.ModelsMode, key: g.key(), title: g.title(), engines: g.Engines, models: g.Models, folders: len(g.Folders), count: len(under[g.key()])}
		out = append(out, tmuxMenuItem{head: head, onSessions: true, label: g.title()})
		out = append(out, under[g.key()]...)
	}
	if len(unknown) > 0 {
		out = append(out, tmuxMenuItem{sep: true, onSessions: true, label: "boundary unknown"})
		out = append(out, unknown...)
	}
	out = append(out, tmuxMenuItem{sep: true, onSessions: true, label: "no boundary"})
	out = append(out, rest...)
	return append(out, commands...)
}

// menuIdentity names a row across a regrouping: its pane, its boundary, or its label.
func menuIdentity(it tmuxMenuItem) string {
	switch {
	case it.paneID != "":
		return "pane:" + it.paneID
	case it.head != nil:
		return "head:" + it.head.key
	}
	return "row:" + it.key + "\x00" + it.label
}

// regroup puts the rows in boundary order and keeps every selection on the row it was on.
func (m menuModel) regroup() menuModel {
	if len(m.bui.groups) == 0 && !m.anyGroupRows() {
		return m
	}
	ids := func(i int) string {
		if i < 0 || i >= len(m.items) {
			return ""
		}
		return menuIdentity(m.items[i])
	}
	sel, sessionSel, commandSel, armed := ids(m.sel), ids(m.sessionSel), ids(m.commandSel), ids(m.armed)
	m.items = menuGroupRows(m.items, m.bui.groups)
	find := func(id string, was int) int {
		if id == "" {
			return was
		}
		for i, it := range m.items {
			if menuIdentity(it) == id {
				return i
			}
		}
		return -1
	}
	m.sel, m.sessionSel, m.commandSel, m.armed = find(sel, m.sel), find(sessionSel, m.sessionSel), find(commandSel, m.commandSel), find(armed, m.armed)
	if m.sel < 0 {
		if rows := m.tabItems(m.tab); len(rows) > 0 {
			m.sel = rows[0]
		}
	}
	return m
}

func (m menuModel) anyGroupRows() bool {
	for _, it := range m.items {
		if it.onSessions {
			return true
		}
	}
	return false
}

// menuHeadRow is a boundary's row: the lock and its name, what it allows, and how many folders
// and sessions it has, on the right.
func menuHeadRow(st gateStyle, it tmuxMenuItem, selected bool, w int, motion surfaceMotion) string {
	h := it.head
	lock := "🔒 "
	if motion.prefs.ASCII {
		lock = "[boundary] "
	}
	marker := " "
	if selected {
		marker = "▎"
	}
	allows := policyText(h.enginesMode, h.engines, "engine") + " · " + policyText(h.modelsMode, shortModels(h.models), "model")
	counts := fmt.Sprintf("%d %s · %d %s", h.folders, plural(h.folders, "folder", "folders"), h.count, plural(h.count, "session", "sessions"))
	paint := func(text, tint string, bold bool) string {
		style := st.fg(tint).Bold(bold)
		if selected {
			style = style.Background(lipgloss.Color(st.th.Raised))
		}
		return style.Render(text)
	}
	name := menuCell(h.title, min(runewidth.StringWidth(oneRow(chatSafe(h.title))), max(w/4, 8)))
	line := paint(marker+lock, st.th.Focus, true) + paint(name, st.th.Text, true) + paint("  ", st.th.Muted, false)
	room := w - lipgloss.Width(line) - runewidth.StringWidth(counts) - 2
	if room >= 8 {
		line += paint(menuCell(allows, room)+"  ", st.th.Muted, false) + paint(counts, st.th.Muted, false)
	} else {
		line += paint(menuCell(allows, max(w-lipgloss.Width(line), 0)), st.th.Muted, false)
	}
	if pad := w - lipgloss.Width(line); pad > 0 && selected {
		line += paint(strings.Repeat(" ", pad), st.th.Muted, false)
	}
	return ansix.Truncate(line, w, "…")
}

// shortModels is each pattern as the lists show a model.
func shortModels(models []string) []string {
	out := make([]string, len(models))
	for i, m := range models {
		out[i] = shortModel(m)
	}
	return out
}
