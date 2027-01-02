package main

import (
	"fmt"
	"path/filepath"
	"strings"

	ansix "github.com/charmbracelet/x/ansi"
)

// The Usage screen's two columns: the bars (usage_screen_bars.go), and the top lists.

// columns is the bars beside the top lists, and every engine under whichever has room.
func (m usageScreenModel) columns(st gateStyle, w int, l usageScreenLayout) []string {
	lw := min(w/2-2, 48)
	rw := w - lw - 3
	key := func(r usageLine) string { return shortHome(r.Key) }
	var right []string
	list := func(title string, rows []usageLine, n, selected int, name func(usageLine) string) {
		if n <= 0 {
			return
		}
		if len(right) > 0 {
			right = append(right, make([]string, l.gap)...)
		}
		right = append(right, usageScreenList(st, rw, title, rows, n, selected, name)...)
	}
	list("Top projects", m.data.project.Rows, l.each, -1, key)
	list("Top models", m.data.day.TopModels, l.each, -1, key)
	list("Top sessions", m.data.session.Rows, l.sessions, m.sel, usageScreenSessionName)
	// Every engine, under the lists where they have room, else under the bars: an engine that is
	// never in the top lists (one used little, or on a model of its own) is still shown, and the
	// engines add up to the week's figures.
	n := len(m.data.engine.Rows)
	engines := func(w int) []string {
		return append([]string{""}, usageScreenList(st, w, "By engine", m.data.engine.Rows, n, -1, key)...)
	}
	need := 2 + n // a blank row, the heading and the engines
	onRight := n > 0 && len(right)+need <= l.rows
	onLeft := n > 0 && !onRight && 1+7+need <= l.rows
	budget := l.rows
	if onRight {
		right = append(right, engines(rw)...)
	}
	if onLeft {
		budget -= need
	}
	days, weeks := usageScreenHistory(budget)
	left := m.days(st, lw, days)
	if onLeft {
		left = append(left, engines(lw)...)
	}
	if weeks > 0 {
		left = append(append(left, ""), m.weeks(st, lw, weeks)...)
	}
	return usageScreenBeside(left, right, lw, l.rows)
}

// reading is the columns while the first reading of the history has found nothing yet: the bars'
// tracks, which the animation runs along, and what is happening beside them.
func (m usageScreenModel) reading(st gateStyle, w int, l usageScreenLayout) []string {
	lw := min(w/2-2, 48)
	days, _ := usageScreenHistory(l.rows)
	right := []string{"", st.text("Reading the history of every engine on this machine."), st.muted("The figures appear here as soon as it is read.")}
	return usageScreenBeside(m.days(st, lw, days), right, lw, l.rows)
}

// usageScreenBeside is left in a column lw cells wide beside right, at most rows rows.
func usageScreenBeside(left, right []string, lw, rows int) []string {
	var out []string
	for i := 0; i < min(max(len(left), len(right)), rows); i++ {
		a, b := "", ""
		if i < len(left) {
			a = left[i]
		}
		if i < len(right) {
			b = right[i]
		}
		out = append(out, a+strings.Repeat(" ", max(lw-ansix.StringWidth(a), 0)+3)+b)
	}
	return out
}

// usageScreenList is a heading and the first n rows by fresh tokens; selected marks one with ▸.
func usageScreenList(st gateStyle, w int, title string, rows []usageLine, n, selected int, name func(usageLine) string) []string {
	cached := w >= 52 // room for the cache reads beside the fresh figure
	nameW := w - 2 - 7
	head := st.section(menuCell(title, nameW+2)) + st.faint(fmt.Sprintf(" %6s", "fresh"))
	if cached {
		nameW -= 12
		head = st.section(menuCell(title, nameW+2)) + st.faint(fmt.Sprintf(" %6s  %10s", "fresh", "cache read"))
	}
	out := []string{head}
	for i, r := range rows[:min(n, len(rows))] {
		mark := "  "
		if i == selected {
			mark = st.fg(st.th.Focus).Bold(true).Render("▸ ")
		}
		line := mark + st.text(menuCell(termSafe(name(r)), nameW)) + st.text(fmt.Sprintf(" %6s", humanTokens(r.Tokens.fresh())))
		if cached {
			line += st.muted(fmt.Sprintf("  %10s", humanTokens(r.Tokens.CacheRead)))
		}
		out = append(out, line)
	}
	if len(rows) == 0 {
		out = append(out, st.faint("  nothing in the last 7 days"))
	}
	return out
}

// usageScreenSessionName names a session row: where it ran and its id; a loop or job by its key.
func usageScreenSessionName(r usageLine) string {
	if r.Loop != "" || r.Job != "" || r.Folder == "" {
		return r.Key
	}
	return filepath.Base(r.Folder) + " · " + r.Engine + " " + r.Key
}
