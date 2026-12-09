package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// How a boundary screen is drawn: the shared header, the screen's title and lines, then the rule,
// the screen's keys (or its note) and the shared keys, which offer no screen switch while a
// boundary screen has the keys. A body taller than the window scrolls to keep line focus shown.

func (m menuModel) boundFrame(title string, body []string, focus int, hints ...string) tea.View {
	st := gateStyle{m.motion.theme()}
	w := max(m.w-3, 30)
	header := m.chrome.header(st, screenSessions, w-1, m.h, menuWaiting(m.items))
	lines := make([]string, 0, m.h)
	for _, h := range header {
		lines = append(lines, " "+h)
	}
	top := []string{" " + st.fg(st.th.Text).Bold(true).Render(ansix.Truncate(title, w-1, "…"))}
	if screenTall(m.h) {
		top = append([]string{""}, append(top, "")...)
	}
	lines = append(lines, top...)
	room := max(m.h-3-len(lines), 1)
	start := 0
	if len(body) > room {
		start = min(max(focus-room/2, 0), len(body)-room)
	}
	for i := start; i < len(body) && i < start+room; i++ {
		lines = append(lines, ansix.Truncate(" "+body[i], w, "…"))
	}
	for len(lines) < m.h-3 {
		lines = append(lines, "")
	}
	hint := screenHints(st, w-1, hints...)
	switch {
	case m.bui.busy:
		hint = []string{st.text("working…")}
	case m.bui.note != "":
		hint = []string{st.fg(st.th.Warning).Render(ansix.Truncate(m.bui.note, w-1, "…"))}
	case len(hint) == 0:
		hint = []string{""}
	}
	lines = append(lines[:max(min(len(lines), m.h-3), 0)], " "+st.fg(st.th.Rule).Render(strings.Repeat("─", w-1)), " "+hint[0], " "+m.chrome.keysLine(st, w-1, screenKeys{esc: "back"}, false))
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	return v
}

// boundView draws the open boundary screen.
func (m menuModel) boundView() tea.View {
	switch m.bui.screen {
	case bsPicker:
		return m.pickerView()
	case bsForm:
		return m.formView()
	case bsConfirm:
		return m.confirmView()
	case bsDetail:
		return m.detailView()
	case bsRestart:
		return m.restartView()
	}
	return m.newView()
}

// cursorLine is a list line with the cursor mark when it is selected.
func cursorLine(st gateStyle, selected bool, text string) string {
	if selected {
		return st.fg(st.th.Focus).Bold(true).Render("▌") + " " + text
	}
	return "  " + text
}

// lockGlyph is the boundary's sign, in words where the terminal is set to ASCII.
func (m menuModel) lockGlyph() string {
	if m.motion.prefs.ASCII {
		return "[boundary] "
	}
	return "🔒 "
}
