package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// The Usage screen's drawing. Top to bottom: today and the last seven days with each token class,
// the accounts' limits (the rows the menu draws), then two columns: a bar per day on the left and
// the top projects, models and sessions on the right. Bars and lists are ordered and sized by
// "fresh" tokens, as a loop's details are: input, cache writes and output, with cache reads apart.

const usageScreenLegend = "fresh = input + cache writes + output"

// usageScreenLayout is what fits: how many rows each list has, and how many of the session list's
// are drawn (0 when the list is dropped, which is the first thing a short window gives up).
type usageScreenLayout struct {
	hints    []string // the session list's keys; none when the list is dropped
	rows     int      // rows for the two columns
	gap      int      // blank rows between lists
	each     int      // rows per list
	sessions int
}

func (m usageScreenModel) inner() int { return max(m.w-4, 20) }

func (m usageScreenModel) fixedRows() int {
	fixed := 4 // the class names, today, the week, and the legend above the columns
	if n := len(m.chrome.limits); n > 0 {
		fixed += n + 2 // a blank row and their heading
	}
	return fixed
}

func (m usageScreenModel) layout() usageScreenLayout {
	// The session list has a row of hints under it; without the list that row is the columns'.
	fit := func(hintRows int) int { return m.h - screenChromeTop(m.h) - hintRows - 1 - m.fixedRows() }
	l := usageScreenLayout{rows: fit(1)}
	if l.rows >= 3*6+2 {
		l.gap = 1
	}
	l.each = min(5, (l.rows-2*l.gap-3)/3)
	l.sessions = min(l.each, len(m.data.session.Rows))
	if l.each < 3 { // too short for three lists: the session list is the first to go
		l.rows, l.gap, l.sessions = fit(0), 0, 0
		l.each = max(min(5, (l.rows-2)/2), 0)
	}
	l.rows = max(l.rows, 0)
	if l.sessions > 0 {
		enter := "⏎ switch to it"
		if row, ok := m.selected(); !ok {
			enter = ""
		} else if !m.data.isOpen(row) {
			enter = usageScreenWhyNot(row)
		}
		if m.note != "" {
			enter = m.note
		}
		l.hints = []string{strings.Join(screenHints(gateStyle{tmuxTheme()}, m.inner(), "↑↓ session", enter), " ")}
	}
	return l
}

func (m usageScreenModel) View() tea.View {
	st := gateStyle{tmuxTheme()}
	w := m.inner()
	l := m.layout()
	lines := m.chrome.header(st, screenUsage, w, m.h, -1)
	lines = append(lines, m.totals(st, w)...)
	lines = append(lines, m.limits(st, w)...)
	lines = append(lines, st.faint(usageScreenLegend))
	switch {
	case m.failed != "":
		lines = append(lines, st.warn(m.failed))
	case m.loaded && m.empty():
		lines = append(lines, st.text("No tokens have been counted yet."),
			st.muted("Usage appears here once an engine has written history on this machine."))
	default:
		lines = append(lines, m.columns(st, w, l)...)
	}
	// The hints and the shared keys are the last rows, whatever the body's height.
	body := m.h - 1 - len(l.hints)
	for len(lines) < body {
		lines = append(lines, "")
	}
	lines = append(lines[:max(min(len(lines), body), 0)], l.hints...)
	lines = append(lines, m.chrome.keysLine(st, w, screenKeys{esc: "close"}, true))
	for i := range lines {
		lines[i] = ansix.Truncate("  "+lines[i], m.w, "")
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	return v
}

func (m usageScreenModel) empty() bool {
	d := m.data.day
	return d.Total == (usageTokens{}) && d.Previous == (usageTokens{}) && len(m.data.session.Rows) == 0 && d.Unreported == 0
}

// totals is today and the last seven days, each class in its own column.
func (m usageScreenModel) totals(st gateStyle, w int) []string {
	state := ""
	switch {
	case !m.loaded && m.failed == "":
		state = "reading"
	case m.indexing:
		state = "indexing"
	}
	// Four columns beside the label; a narrow window gets narrower columns and shorter names.
	const label = 12
	cw := min(13, (w-label)/4)
	names := []string{"input", "cache write", "cache read", "output"}
	if cw < 13 {
		names = []string{"input", "cache wr", "cache rd", "output"}
	}
	cell := func(v string) string { return fmt.Sprintf("%*s", cw, v) }
	row := func(name string, t usageTokens) string {
		return st.text(menuCell(name, label)) + st.text(cell(humanTokens(t.Input))+cell(humanTokens(t.CacheWrite))+cell(humanTokens(t.CacheRead))+cell(humanTokens(t.Output)))
	}
	d := m.data.day
	week := row("Last 7 days", d.Total)
	if n := d.Unreported; n > 0 {
		week += st.muted(fmt.Sprintf("   %d job %s: %s", n, plural(n, "run", "runs"), usageTokensNotReported))
	}
	out := []string{
		st.muted(menuCell(state, label)) + st.faint(cell(names[0])+cell(names[1])+cell(names[2])+cell(names[3])),
		row("Today", d.Today), week,
	}
	for i := range out {
		out[i] = ansix.Truncate(out[i], w, "…")
	}
	return out
}

// limits are the accounts' limit rows, drawn by the menu's own row (accountReading.line).
func (m usageScreenModel) limits(st gateStyle, w int) []string {
	if len(m.chrome.limits) == 0 {
		return nil
	}
	labelW := 8
	for _, r := range m.chrome.limits {
		labelW = max(labelW, min(24, ansix.StringWidth(r.Label)))
	}
	labelW = min(labelW, max(8, w-50))
	out := []string{"", ansix.Truncate(st.section(menuCell("Limits", labelW))+"  "+st.muted(menuCell("week left", 16)+"  "+menuCell("resets", 11)+"  5-hour left"), w, "…")}
	now := time.Now()
	if m.act.now != nil {
		now = m.act.now()
	}
	for _, r := range m.chrome.limits {
		out = append(out, ansix.Truncate(r.line(st, now, labelW), w, "…"))
	}
	return out
}
