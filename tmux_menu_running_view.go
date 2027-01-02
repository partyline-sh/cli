package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"
)

// How the running list and the Sessions tab's running text are drawn (tmux_menu_running.go).

// runLine is one row of the list.
func runLine(r menuRunRow, left bool, now time.Time) string {
	switch {
	case r.all:
		return "Stop all"
	case r.toLeft:
		return "Left running from closed sessions →"
	}
	row := psEntryRow("", r.e, now)
	line := fmt.Sprintf("%-6s %s", row[1], row[2])
	for _, c := range []string{row[3], row[4], row[5]} {
		if c != "" {
			line += "  " + c
		}
	}
	if left {
		line = r.session + " · " + line
	}
	return line
}

func (m menuModel) runView(st gateStyle) tea.View {
	now := time.Now()
	var lines []string
	for i, r := range m.run.rows {
		text := runLine(r, m.run.left, now)
		if r.all {
			n := len(r.chosen(m.run.rows))
			text = fmt.Sprintf("Stop all %d", n)
			if matched := m.runMatched(); matched > 0 && i != m.run.armed {
				text += fmt.Sprintf(" (%d matched by folder or compose not included)", matched)
			}
		}
		if i == m.run.armed {
			verb := "stop "
			if r.all {
				verb, text = "", strings.ToLower(text[:1])+text[1:]
			}
			text = "sure? press " + menuConfirmKey + " — " + verb + text
		}
		mark := "  "
		if i == m.run.sel {
			mark = "▸ "
		}
		lines = append(lines, mark+runewidth.Truncate(text, max(m.w-12, 30), "…"))
	}
	lines = append(lines, "", "↑↓ move · ⏎ stop, then y · esc back")
	if m.run.note != "" {
		lines = append(lines, m.run.note)
	}
	title := " running · " + m.run.title + " "
	if m.run.left {
		title = " left running from closed sessions "
	}
	v := tea.NewView(modalBox(st, max(m.w, 40), max(m.h, 8), title, lines))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	return v
}

func (m menuModel) runMatched() int {
	n := 0
	for _, r := range m.run.rows {
		if !r.all && !r.toLeft && r.e.matchedOnly() {
			n++
		}
	}
	return n
}

// closeStops is how many a close of the highlighted session would stop; all is every row (while
// a tab is drawn m.items is only its own, tmux_menu_click.go).
func closeStops(all []tmuxMenuItem, sessionSel int) int {
	if sessionSel < 0 || sessionSel >= len(all) {
		return 0
	}
	return all[sessionSel].runningStop
}

// closeLabel is the x confirmation's text when the highlighted session has something running.
func (m menuModel) closeLabel(it tmuxMenuItem) tmuxMenuItem {
	if it.stops && m.closeStops > 0 {
		it.label = fmt.Sprintf("Close and stop %d running", m.closeStops)
	}
	return it
}

// menuRunningCell is the row's muted running summary, fitted to w cells.
func menuRunningCell(it tmuxMenuItem, w int) string {
	if it.running == "" || w <= 0 {
		return ""
	}
	return strings.TrimRight(menuCell(it.running, w), " ")
}
