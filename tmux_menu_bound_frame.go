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
	header := m.chrome.header(st, m.homeScreen(), w-1, m.h, m.homeCount())
	lines := make([]string, 0, m.h)
	for _, h := range header {
		lines = append(lines, " "+h)
	}
	var top []string
	switch {
	case title != "":
		top = []string{" " + st.fg(st.th.Text).Bold(true).Render(ansix.Truncate(title, w-1, "…"))}
		if screenTall(m.h) {
			top = append([]string{""}, append(top, "")...)
		}
	case screenTall(m.h): // the list's own heading is its first line
		top = []string{""}
	}
	lines = append(lines, top...)
	// Under the body: a note (a refusal, a result, what a second key press does) on up to two rows of
	// its own, the rule, the screen's keys on up to two rows where the window has room, and the
	// shared keys.
	hint := screenHints(st, w-1, hints...)
	if len(hint) > 2 || len(hint) > 1 && m.h < 24 {
		hint = hint[:1+min(1, max(m.h-23, 0))]
	}
	switch {
	case m.bui.busy:
		hint = []string{st.text("working…")}
	case len(hint) == 0:
		hint = []string{""}
	}
	var note []string
	if m.bui.note != "" && !m.bui.busy {
		for _, l := range strings.Split(ansix.Wordwrap(m.bui.note, w-1, " "), "\n") {
			if len(note) < 2 {
				note = append(note, " "+st.fg(st.th.Warning).Render(ansix.Truncate(l, w-1, "…")))
			}
		}
	}
	var bottom []string
	bottom = append(bottom, note...)
	bottom = append(bottom, " "+st.fg(st.th.Rule).Render(strings.Repeat("─", w-1)))
	for _, h := range hint {
		bottom = append(bottom, " "+h)
	}
	bottom = append(bottom, " "+m.boundKeysLine(st, w-1))
	room := max(m.h-len(bottom)-len(lines), 1)
	start := 0
	if len(body) > room {
		start = min(max(focus-room/2, 0), len(body)-room)
	}
	for i := start; i < len(body) && i < start+room; i++ {
		lines = append(lines, ansix.Truncate(" "+body[i], w, "…"))
	}
	for len(lines) < m.h-len(bottom) {
		lines = append(lines, "")
	}
	lines = append(lines[:max(min(len(lines), m.h-len(bottom)), 0)], bottom...)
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
	case bsList:
		return m.listView()
	case bsMove:
		return m.moveView()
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

// boundKeysLine is the shared keys under a boundary screen: on the Boundaries list the screen
// switches and esc closes; on every other screen esc goes back and nothing switches.
func (m menuModel) boundKeysLine(st gateStyle, w int) string {
	if m.bui.screen == bsList {
		return m.chrome.keysLine(st, w, screenKeys{esc: "close"}, true)
	}
	return m.chrome.keysLine(st, w, screenKeys{esc: "back"}, false)
}

// homeCount is what needs the person on the screen the header highlights: the sessions waiting on
// Sessions, the boundaries that are not ok on Boundaries.
func (m menuModel) homeCount() int {
	if m.bui.home != bsList {
		return menuWaiting(m.items)
	}
	n := 0
	for _, b := range m.summaryNow().Boundaries {
		if b.Status != boundaryOK {
			n++
		}
	}
	return n
}
