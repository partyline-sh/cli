package main

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// View draws All sessions in the window the four screens share: the shared header, the counts,
// the project tree beside the highlighted session's details, this screen's keys and the shared
// keys. No frames: the columns are told apart by a rule between them.
func (m launcherPopup) View() tea.View {
	a := m.menu
	st := gateStyle{a.motion.theme()}
	w, h := a.w, a.h
	var lines []string
	if modal := launcherModal(a, st); modal != "" {
		lines = strings.Split(modal, "\n")
	} else {
		inner := max(w-4, 1) // the window's two-cell margin
		lines = append(m.chrome.header(st, screenAll, inner, h, 0), launcherHeader(a, st, inner))
		if screenTall(h) {
			lines = append(lines, "")
		}
		room := max(1, a.bodyH())
		left := max(min(inner-12, 24), inner*58/100)
		right := max(inner-left-2, 1)
		list, detail := launcherListLines(a, st, left, room), launcherDetailLines(a, st, right, room)
		for i := 0; i < room; i++ {
			row, side := "", ""
			if i < len(list) {
				row = list[i]
			}
			if i < len(detail) {
				side = detail[i]
			}
			lines = append(lines, jobsPad(row, left)+st.faint("│ ")+side)
		}
		if screenTall(h) {
			lines = append(lines, "")
		}
		// Search and rename take the letters, so the switch keys are not offered while one is open.
		keys := screenKeys{search: !a.filter, help: true, esc: "close"}
		if a.focusR {
			keys.esc = "back"
		}
		// Only where esc does clear: an open search box, or a marked set. With a search applied
		// and its box closed, esc closes the window, and the line must not promise otherwise.
		if len(a.marked) > 0 || a.filter {
			keys.esc = "clear"
		}
		lines = append(lines, st.fg(st.th.Rule).Render(strings.Repeat("─", inner)), launcherFooter(a, st, inner), m.chrome.keysLine(st, inner, keys, !a.filter && !a.renaming))
		for i := range lines {
			lines[i] = "  " + lines[i]
		}
	}
	if len(lines) > h {
		lines = lines[:h]
	}
	for i := range lines {
		lines[i] = ansix.Truncate(lines[i], w, "")
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	return v
}

// launcherHeader is the counts (projects, sessions, how many are live), then the order or the
// search being typed, and the key that shows the automated sessions left out.
func launcherHeader(a *aiMenu, st gateStyle, w int) string {
	projects, live := map[string]bool{}, 0
	for _, s := range a.view {
		projects[s.projKey()] = true
		if a.live[s.ID] || s.Status == "active" || s.Status == "waiting" {
			live++
		}
	}
	plural := func(n int, what string) string {
		if n == 1 {
			return "1 " + what
		}
		return fmt.Sprintf("%d %ss", n, what)
	}
	line := plural(len(projects), "project") + " · " + plural(len(a.view), "session")
	if live > 0 {
		line += fmt.Sprintf(" · %d live", live)
	}
	out := st.faint(line) + "        "
	switch {
	case a.filter:
		out += st.fg(st.th.Focus).Render("/ " + a.query + "▏")
	case a.query != "":
		out += st.fg(st.th.Focus).Render("/ " + a.query)
	default:
		out += st.faint("sorted by " + a.sort.label())
	}
	if hidden := a.hiddenAgentCount(); hidden > 0 {
		label := fmt.Sprintf(" show %d automated", hidden)
		if a.showAll {
			label = " hide automated"
		}
		out += "   " + st.fg(st.th.Focus).Bold(true).Render("a") + st.faint(label)
	}
	if up := a.updateLine; up != "" {
		out += "   " + st.fg(st.th.Focus).Render(up)
	}
	return ansix.Truncate(out, w, "…")
}

// launcherListLines is the visible window of the tree, the selected row on the raised background.
func launcherListLines(a *aiMenu, st gateStyle, w, room int) []string {
	if len(a.rows) == 0 {
		return []string{st.muted("no sessions match")}
	}
	var out []string
	for i := a.top; i < len(a.rows) && len(out) < room; i++ {
		r, sel := a.rows[i], i == a.cursor
		var row string
		if r.header() {
			row = launcherHeaderRow(a, st, r, sel)
		} else {
			row = launcherSessionRow(a, st, r, sel)
		}
		row = ansix.Truncate(row, w-1, "…")
		if sel {
			// Each styled run ends in a reset; put the row's background back after it.
			base := ansix.Style{}.BackgroundColor(lipgloss.Color(st.th.Raised)).String()
			row = base + strings.ReplaceAll(jobsPad(row, w-1), ansix.ResetStyle, ansix.ResetStyle+base) + ansix.ResetStyle
		}
		out = append(out, row)
	}
	return out
}

// launcherHeaderRow is a project: the fold arrow and its name, with its count while it is folded;
// or the row the projects not used in a month fold under.
func launcherHeaderRow(a *aiMenu, st gateStyle, r treeRow, sel bool) string {
	open := a.expandedRow(r)
	arrow := "▸ "
	if open {
		arrow = "▾ "
	}
	if r.proj == oldProjectsKey {
		if open {
			return st.muted(arrow + fmt.Sprintf("%d projects last used over 30 days ago", r.count))
		}
		return st.faint(arrow + fmt.Sprintf("%d more projects, last used over 30 days ago", r.count))
	}
	active, waiting := false, false
	for j := range a.view {
		if s := a.view[j]; rowMember(r, &s) {
			active = active || a.live[s.ID] || s.Status == "active"
			waiting = waiting || s.Status == "waiting"
		}
	}
	name, indent := projLabel(r.proj), ""
	if r.group {
		name, indent = "⤷ worktrees", "  "
	}
	nameStyle := st.fg(st.th.Text)
	if !open {
		nameStyle = st.fg(st.th.Muted)
	}
	row := indent + st.faint(arrow) + nameStyle.Bold(sel).Render(name)
	if !open {
		// Folded, the row is all there is to see of the project: how much is in it, and whether
		// any of it is running or waiting.
		row += st.faint(fmt.Sprintf("  %d", r.count))
		if dot := launcherDot(st, active, waiting); dot != "" {
			row += " " + dot
		}
	}
	return row
}

// launcherDot marks a running session: green while it works, the warning colour while it waits
// on the person. Nothing for a session that is not running.
func launcherDot(st gateStyle, active, waiting bool) string {
	switch {
	case waiting:
		return st.fg(st.th.Warning).Render("●")
	case active:
		return st.fg(st.th.Success).Render("●")
	}
	return ""
}

// launcherEngine is an engine's name in its colour.
func launcherEngine(st gateStyle, tool string, width int) string {
	colour := st.th.Muted
	switch tool {
	case "claude":
		colour = st.th.Claude
	case "codex":
		colour = st.th.Codex
	case "gemini", "antigravity":
		colour = st.th.Gemini
	}
	return st.fg(colour).Render(fmt.Sprintf("%-*s", width, toolLabel(tool)))
}

// launcherSessionRow is a session under its project: a dot if it is running, its age, the engine
// in its colour, a star if pinned, where it lives (a worktree, an adopted home) and its title.
func launcherSessionRow(a *aiMenu, st gateStyle, r treeRow, sel bool) string {
	s := a.view[r.sessIdx]
	indent := "  "
	if r.group {
		indent = "    "
	}
	live := a.live[s.ID] || s.Status == "active" || s.Status == "waiting"
	mark := launcherDot(st, live, s.Status == "waiting")
	if mark == "" {
		mark = " "
	}
	if a.marked[s.ID] {
		mark = st.fg(st.th.Focus).Render("✓")
	}
	age := st.muted
	if live {
		age = st.text
	}
	marks := "  "
	if a.meta[s.ID].Pinned {
		marks = st.fg(st.th.Focus).Render("★") + " "
	}
	if s.WtName != "" {
		marks += st.faint("⤷"+trunc(s.WtName, 20)) + " "
	}
	if s.root != "" {
		marks += st.faint("⌂"+trunc(filepath.Base(s.root), 14)) + " "
	}
	title := a.displayTitle(s)
	excerpt, inConv := a.inConv[searchMenuKey(s.Tool, s.ID)]
	if inConv {
		title = trunc(title, 28) // room for the words that were found
	}
	name := st.fg(st.th.Text).Bold(sel).Render(title)
	switch {
	case a.displayTitle(s) == "":
		// Every message in it is one partyline injected (chat wakes, Stop hook feedback): say so
		// rather than leave a blank row.
		name = st.faint("only partyline's messages")
	case a.untitled(s):
		name = st.fg(st.th.Faint).Bold(sel).Render("untitled")
		if r.more > 0 {
			name += st.faint(fmt.Sprintf("  + %d more untitled", r.more))
		}
	}
	if inConv {
		// Found by what was said in it, not by its row: say so, with the words around the match.
		name += st.faint("  in conversation: " + termSafe(excerpt))
	}
	return indent + mark + " " + age(fmt.Sprintf("%-4s ", humanAge(s.LastActive))) + launcherEngine(st, s.Tool, 7) + marks + name
}

// launcherFooter is this screen's keys; a flash or a selection replaces them while it is current.
func launcherFooter(a *aiMenu, st gateStyle, w int) string {
	hints := []string{"↑↓ move", "←→ fold", "⏎ open in a tab", "| split", "r rename", "x delete", "a automated"}
	switch r := a.curRow(); {
	case a.flash != "":
		// A flash can carry a session title or a filesystem error: escapes and controls are
		// stripped so they cannot restyle the popup or reach the terminal.
		return ansix.Truncate(st.text(termSafe(ansix.Strip(a.flash))), w, "…")
	case len(a.marked) > 0:
		count := fmt.Sprintf("%d selected", len(a.marked))
		return st.text(count) + "   " + screenHints(st, w-len(count)-3, "⏎ open all in one tab", "space toggle")[0]
	case a.focusR:
		hints = []string{"↑↓ scroll", "tab back to the list"}
	case r != nil && r.more > 0:
		hints = []string{"↑↓ move", "→ show the untitled sessions", "⏎ open in a tab", "x delete"}
	case r != nil && r.header():
		hints = []string{"↑↓ move", "←→ ⏎ fold", "x delete its sessions", "a automated"}
		if r.proj == oldProjectsKey {
			hints = []string{"↑↓ move", "←→ ⏎ fold"}
		}
	}
	return screenHints(st, w, hints...)[0]
}

// hiddenAgentCount is how many agent-made sessions the list leaves out until `a` shows them.
func (m *aiMenu) hiddenAgentCount() int {
	n := 0
	for _, s := range m.all {
		if isAgentSession(s) || s.DeadWt {
			n++
		}
	}
	return n
}
