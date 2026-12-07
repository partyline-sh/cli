package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
)

// The Usage screen's two columns: a bar per day, and the top lists.

// columns is the bar per day beside the top lists.
func (m usageScreenModel) columns(st gateStyle, w int, l usageScreenLayout) []string {
	lw := min(w/2-2, 48)
	rw := w - lw - 3
	left := m.days(st, lw)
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
	key := func(r usageLine) string { return shortHome(r.Key) }
	list("Top projects", m.data.project.Rows, l.each, -1, key)
	list("Top models", m.data.day.TopModels, l.each, -1, key)
	list("Top sessions", m.data.session.Rows, l.sessions, m.sel, usageScreenSessionName)
	var out []string
	for i := 0; i < min(max(len(left), len(right)), l.rows); i++ {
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

// days is a bar per day, newest first, each with its figure: the bar's length is never the only
// way to read it.
func (m usageScreenModel) days(st gateStyle, w int) []string {
	out := []string{st.section("Per day") + st.faint("  fresh")}
	var top int64 = 1
	for _, d := range m.data.day.Rows {
		if f := d.Tokens.fresh(); f > top {
			top = f
		}
	}
	bar := max(w-10-1-6, 1)
	for _, d := range m.data.day.Rows {
		label := d.Key
		if t, err := time.Parse("2006-01-02", d.Key); err == nil {
			label = t.Format("Mon 01-02")
		}
		n := int(d.Tokens.fresh() * int64(bar) / top)
		if d.Tokens.fresh() > 0 {
			n = max(n, 1)
		}
		out = append(out, st.muted(menuCell(label, 10))+st.fg(st.th.Focus).Render(strings.Repeat("█", n))+strings.Repeat(" ", bar-n+1)+st.text(fmt.Sprintf("%6s", humanTokens(d.Tokens.fresh()))))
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
