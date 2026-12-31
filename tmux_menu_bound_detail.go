package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// A boundary's screen: what it allows, its folders, the sessions in it (engine, model, state, and
// "restart to apply" when its rules changed after the session started), the running sessions that
// can still read its folders, what is off in it and what it does not cover. On a session: ⏎ goes to
// it, r restarts it (r again), x says why it is in the boundary and closes it (x again), f takes its
// folder out instead (f again). ⇧R restarts every session waiting for a restart, after a
// confirmation (tmux_menu_bound_restart.go); m moves a session in; d removes the boundary (d again).

// hereRows is the open sessions in g.
func hereRows(items []tmuxMenuItem, g boundaryGroup) []tmuxMenuItem {
	var out []tmuxMenuItem
	for _, it := range items {
		if it.paneID != "" && it.bound.in && it.bound.group == g.key() {
			out = append(out, it)
		}
	}
	return out
}

// stateCell is a session's state as the boundary's screen marks it.
func stateCell(st gateStyle, status string) string {
	switch status {
	case "active":
		return st.text("/ working")
	case "waiting":
		return st.fg(st.th.Warning).Render("!! needs you")
	case "":
		return ""
	}
	return st.muted("· " + status)
}

// boundaryMCPLines is the MCP servers a boundary's sessions may use (boundary_mcp.go): Partyline's
// own, always, then the ones it lists.
func boundaryMCPLines(st gateStyle, g boundaryGroup) []string {
	if g.MCPMode == policyAny {
		return []string{st.muted("MCP         ") + "not limited (other boundaries still withhold claims)"}
	}
	line := partylineMCP + st.muted(" (always)")
	for _, name := range g.MCP {
		line += st.muted(" · ") + name
	}
	return []string{st.muted("MCP         ") + line}
}

func (m menuModel) detailView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, _ := m.groupByKey(m.bui.group)
	info := boundaryInfoOf(g, m.items, nil)
	def := g.DefaultModel
	if def == "" {
		def = defaultModelLabel(g.ModelsMode)
	}
	folders := "none yet: move a session in with m, or `ptln boundary add <dir> --to " + quoteArg(g.Name) + "`"
	if len(info.Folders) > 0 {
		var paths []string
		for _, f := range info.Folders {
			paths = append(paths, tildeHome(f))
		}
		folders = strings.Join(paths, ", ")
	}
	body := []string{st.muted("ALLOWED     ") + policyText(g.EnginesMode, g.Engines, "engine") + " · " + policyText(g.ModelsMode, g.Models, "model"), st.muted("STARTS ON   ") + def}
	body = append(body, boundaryMCPLines(st, g)...)
	body = append(body, st.muted("FOLDERS     ")+folders)
	if info.Status == boundaryBlocked {
		body = append(body, st.fg(st.th.Danger).Render("BLOCKED     "+info.Why))
	}
	body = append(body, "", st.section("sessions here"))
	here := hereRows(m.items, g)
	focus := len(body)
	for i, it := range here {
		if i == m.bui.sel {
			focus = len(body)
		}
		title := menuCell(strings.TrimSpace(it.label), 24)
		if i == m.bui.sel {
			title = st.fg(st.th.Text).Bold(true).Render(title)
		}
		line := st.fg(st.th.Warning).Render(menuCell(rowRef(it), 3)) + " " + title + " " + st.muted(menuCell(menuEngine(it), 9)) + " " + menuCell(menuModelName(it), 20) + " " + stateCell(st, it.status)
		switch {
		case it.bound.outside:
			line += "  " + st.fg(st.th.Danger).Render(menuOutsideBoundary+" · on "+it.bound.model)
		case rulesState(it, g) == rulesApply:
			line += "  " + st.fg(st.th.Warning).Render(rulesApply)
		case rulesState(it, g) == rulesUnknown:
			line += "  " + st.muted("rules not known · restart to check")
		}
		body = append(body, cursorLine(st, i == m.bui.sel, line))
	}
	if len(here) == 0 {
		body = append(body, "  "+st.muted("none: m moves one in, n starts one"))
	}
	stale, unknown := staleHere(m.items, g)
	forIndex := slices.DeleteFunc(slices.Clone(stale), func(it tmuxMenuItem) bool { return slices.Contains(it.staleFor, g.key()) })
	stale = slices.DeleteFunc(stale, func(it tmuxMenuItem) bool { return !slices.Contains(it.staleFor, g.key()) })
	staleRow := func(it tmuxMenuItem) string {
		line := "  " + st.fg(st.th.Warning).Render(menuCell(it.num, 3)) + " " + menuCell(strings.TrimSpace(it.label), 24) + " " + st.muted(menuEngine(it))
		if it.status == "active" {
			line += "  " + st.fg(st.th.Warning).Render(workingNow)
		}
		return line
	}
	switch {
	case slices.ContainsFunc(stale, func(it tmuxMenuItem) bool { return slices.Contains(it.staleFor, staleMCP) }):
		body = append(body, "", st.section("need a restart to be kept from this boundary, or for their MCP servers"))
	case len(stale) > 0 || unknown > 0:
		body = append(body, "", st.section("need a restart to be kept from this boundary"))
	}
	for _, it := range stale {
		body = append(body, staleRow(it))
	}
	// Sessions that read no boundary and were started before the conversation search index was
	// kept from sessions: listed on every boundary's screen, because the index is no boundary's.
	if len(forIndex) > 0 {
		body = append(body, "", st.section("need a restart to be kept from the search index (they read no boundary)"))
	}
	for _, it := range forIndex {
		body = append(body, staleRow(it))
	}
	if unknown > 0 {
		body = append(body, "  "+st.muted(fmt.Sprintf("%d more need a restart, but which boundary they can read could not be worked out (`ptln boundary check` in their folder says why); %s leaves them", unknown, shiftKey("R"))))
	}
	body = append(body, "",
		st.muted("OFF HERE    memory · chat · phone · loops · jobs · the dispute service · Slack"),
		st.muted("NOT COVERED sessions not started by Partyline · MCP tools · where a model is served from · engines with no read block"))
	right := fmt.Sprintf("%d %s", len(here), plural(len(here), "session", "sessions"))
	if info.ToRestart > 0 || len(forIndex) > 0 {
		right += fmt.Sprintf(" · %d to restart", info.ToRestart+len(forIndex))
	}
	hints := []string{"↑↓ session", "⏎ go to it", "r restart it", "x take it out", "m move one in", "n new session here", "e edit", shiftKey("R") + " restart waiting", "d remove boundary"}
	if len(here) == 0 {
		hints = []string{"m move one in", "n new session here", "e edit", shiftKey("R") + " restart waiting", "d remove boundary"}
	}
	return m.boundFrame(m.titleRight(m.lockGlyph()+g.title(), st.muted(right)), body, focus, hints...)
}

func (m menuModel) detailKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	g, _ := m.groupByKey(m.bui.group)
	here := hereRows(m.items, g)
	armed := m.bui.armed
	m.bui.armed = ""
	var it tmuxMenuItem
	on := m.bui.sel < len(here)
	if on {
		it = here[m.bui.sel]
	}
	switch {
	case armed != "" && k.Text == menuConfirmKey:
		if !m.keys.deliberate() {
			m.bui.armed, m.bui.note = armed, tooSoon
			return m, nil
		}
		switch {
		case armed == "d":
			return m.boundChange(func() (string, error) { return m.act.bound.rmGroup(g) })
		case !on:
		case armed == "r":
			return m.detailRestart(it, g, true)
		case armed == "x":
			return m.detailClose(it, g, true)
		case armed == "f":
			return m.detailFolderOut(it, g, true)
		}
	case k.String() == "esc":
		return m.closeBound(""), nil
	case k.String() == "up" && len(here) > 0:
		m.bui.sel = (m.bui.sel + len(here) - 1) % len(here)
	case k.String() == "down" && len(here) > 0:
		m.bui.sel = (m.bui.sel + 1) % len(here)
	case k.Text == "n":
		return m.openNew(bsDetail)
	case k.Text == "e":
		return m.openForm(&g, bsDetail)
	case k.Text == "m":
		return m.openMove(g, bsDetail), nil
	case k.Text == "R":
		return m.openRestart(g, bsDetail), nil
	case k.Text == "d":
		m.bui.armed = "d"
		m.keys.arm()
		m.bui.note = fmt.Sprintf("y removes %s and its %d %s: nothing in them is restricted or kept from other sessions any more. Any other key keeps it", g.title(), len(g.Folders), plural(len(g.Folders), "folder", "folders"))
		return m, nil
	case !on:
	case k.String() == "enter":
		for i := range m.items {
			if m.items[i].paneID == it.paneID {
				return m.choose(i)
			}
		}
	case k.Text == "r":
		return m.detailRestart(it, g, false)
	case k.Text == "x":
		return m.detailClose(it, g, false)
	case k.Text == "f":
		return m.detailFolderOut(it, g, false)
	}
	return m, nil
}
