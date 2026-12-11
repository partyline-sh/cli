package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// A boundary's screen: what it allows, its folders (x takes one out, after a second x), the
// sessions in it, the running sessions that can still read its folders (⇧R restarts them on
// their conversation, after a confirmation: tmux_menu_bound_restart.go), what is off in it and
// what it does not cover. d removes the boundary,
// after a second d.

func (m menuModel) detailView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, _ := m.groupByKey(m.bui.group)
	def := g.DefaultModel
	if def == "" {
		def = "none: a session names its model"
	}
	body := []string{
		st.muted("ALLOWED     ") + noneOr(g.Engines) + " · " + noneOr(g.Models),
		st.muted("STARTS ON   ") + def, "", st.section("folders")}
	focus := len(body)
	for i, f := range g.Folders {
		if i == m.bui.sel {
			focus = len(body)
		}
		body = append(body, cursorLine(st, i == m.bui.sel, tildeHome(f.Path)))
	}
	if len(g.Folders) == 0 {
		body = append(body, "  "+st.muted("none yet: put a session in it with "+menuBoundaryKey+" on its row, or `ptln boundary add <dir> --to "+quoteArg(g.Name)+"`"))
	}
	body = append(body, "", st.section("sessions here"))
	here, stale := 0, 0
	for _, it := range m.items {
		if it.paneID == "" || !it.bound.in || it.bound.group != g.key() {
			continue
		}
		here++
		state := st.fg(st.th.Success).Render("ok")
		if it.bound.outside {
			state = st.fg(st.th.Danger).Render(menuOutsideBoundary + " · on " + it.bound.model)
		}
		body = append(body, "  "+menuCell(it.num, 3)+" "+menuCell(strings.TrimSpace(it.label), 22)+" "+menuCell(menuModelName(it), 20)+" "+state)
	}
	if here == 0 {
		body = append(body, "  "+st.muted("none"))
	}
	staleList, unknown := staleHere(m.items, g)
	stale = len(staleList)
	forIndex := slices.DeleteFunc(slices.Clone(staleList), func(it tmuxMenuItem) bool { return slices.Contains(it.staleFor, g.key()) })
	staleList = slices.DeleteFunc(staleList, func(it tmuxMenuItem) bool { return !slices.Contains(it.staleFor, g.key()) })
	if len(staleList) > 0 || unknown > 0 {
		body = append(body, "", st.section("need a restart to be kept from this boundary"))
	}
	staleRow := func(it tmuxMenuItem) string {
		line := "  " + menuCell(it.num, 3) + " " + menuCell(strings.TrimSpace(it.label), 22) + " " + st.muted(menuEngine(it))
		if it.status == "active" {
			line += "  " + st.fg(st.th.Warning).Render(workingNow)
		}
		return line
	}
	for _, it := range staleList {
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
		body = append(body, "  "+st.muted(fmt.Sprintf("%d more need a restart, but which boundary they can read could not be worked out (`ptln boundary check` in their folder says why); R leaves them", unknown)))
	}
	body = append(body, "",
		st.muted("OFF HERE    memory · chat · phone · loops · jobs · the dispute service · Slack"),
		st.muted("NOT COVERED sessions not started by Partyline · MCP tools · where a model is served from · engines with no read block"))
	hints := []string{"↑↓ folder", "n new session here", "e edit", "x remove folder", "d remove boundary"}
	if stale > 0 {
		hints = append([]string{shiftKey("R") + " restart those"}, hints...)
	}
	return m.boundFrame(m.lockGlyph()+g.title(), body, focus, hints...)
}

func (m menuModel) detailKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	g, _ := m.groupByKey(m.bui.group)
	armed := m.bui.armed
	m.bui.armed = ""
	switch {
	case k.String() == "esc":
		return m.closeBound(""), nil
	case k.String() == "up" && len(g.Folders) > 0:
		m.bui.sel = (m.bui.sel + len(g.Folders) - 1) % len(g.Folders)
	case k.String() == "down" && len(g.Folders) > 0:
		m.bui.sel = (m.bui.sel + 1) % len(g.Folders)
	case k.Text == "n":
		return m.openNew(bsDetail)
	case k.Text == "e":
		return m.openForm(&g, bsDetail)
	case k.Text == "R":
		return m.openRestart(g), nil
	case k.Text == "x" && m.bui.sel < len(g.Folders):
		f := g.Folders[m.bui.sel]
		if armed != "x" {
			m.bui.armed = "x"
			m.bui.note = "x again takes " + tildeHome(f.Path) + " out of " + g.title() + ": its marker goes, and nothing restricts the sessions in it any more"
			if len(g.Folders) == 1 {
				m.bui.note += ". It is the last folder, so the boundary goes with it"
			}
			return m, nil
		}
		return m.boundChange(func() (string, error) { return m.act.bound.rmFolder(f.Path) })
	case k.Text == "d":
		if armed != "d" {
			m.bui.armed = "d"
			m.bui.note = fmt.Sprintf("d again removes %s and its %d %s: nothing in them is restricted or kept from other sessions any more", g.title(), len(g.Folders), plural(len(g.Folders), "folder", "folders"))
			return m, nil
		}
		return m.boundChange(func() (string, error) { return m.act.bound.rmGroup(g) })
	}
	return m, nil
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
