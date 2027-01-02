package main

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"partyline.sh/partyline/internal/brand"
)

// listBody is the menu between the shared header and the keys, for a window h rows under the
// header and w cells wide: the limits, the heading, the lines about the list and the rows. A blank
// row separates those blocks while every row still fits, and two rows too while every row fits
// that way; a short window gives up the blank rows before it gives up a single row, and a list that does not fit then gives up one row per ↑/↓
// more marker it shows. m.items, m.sel and m.armed are the tab's own.
func (m menuModel) listBody(st gateStyle, all []tmuxMenuItem, w, h int) []string {
	lay := m.listLayout(st, all, w, h, 0)
	return lay.lines
}

// menuHit is what a line of the body is, for a click: a row of the tab (its index in m.items) or
// the line of handed-off work under one.
type menuHit struct {
	row  int // -1: nothing to click
	subs bool
}

// menuLayout is the body's lines, what each is, and what did not fit: rows (a ↑/↓ more marker is
// showing) or lines of handed-off work.
type menuLayout struct {
	lines            []string
	hits             []menuHit
	rowsCut, subsCut bool
}

// listLayout is listBody with take rows at the bottom left for the task box (tmux_menu_dispatch.go):
// they come out of the rows' space, never out of the limits or the notes.
func (m menuModel) listLayout(st gateStyle, all []tmuxMenuItem, w, h, take int) menuLayout {
	// A heading, not a second tab bar: the shared strip above already has one, and two rows of
	// tabs with a rule under each read as two menus. tab still turns the page.
	heading := " " + st.section("Open tabs") + "  " + st.muted("tab commands")
	if m.tab == 1 {
		heading = " " + st.section("Commands") + "  " + st.muted("tab open tabs")
	}
	if m.tab == 0 && (m.filtering || m.filter != "") {
		heading += "  / " + m.filter
	}
	reserve := 4 // the heading, then the rule, this screen's keys and the shared keys
	var limits []string
	if len(m.limits) > 0 && h >= 10 {
		table := limitsTable(st, m.limits, time.Now(), w-1)
		limits = append(limits, " "+table[0])
		reserve++
		for i, row := range table[1:] {
			if reserve >= h-4 {
				limits = append(limits, fmt.Sprintf(" +%d more account(s)", len(m.limits)-i))
				reserve++
				break
			}
			limits = append(limits, " "+row)
			reserve++
		}
	}
	if summary := menuSummary(all); summary != "" && lipgloss.Width(heading)+len([]rune(summary))+2 <= w {
		heading += strings.Repeat(" ", w-lipgloss.Width(heading)-lipgloss.Width(summary)) + st.muted(summary)
	}
	var notes []string
	if m.tab == 0 && h >= 10 { // on Commands the entry itself is listed
		note := " " + st.key(brand.ShiftKey(menuWebPageKey), "web page in your browser")
		if m.webAddr != "" {
			note += st.muted(" · " + m.webAddr)
		}
		notes = append(notes, ansix.Truncate(note, w, "…"))
	}
	if m.tab == 1 && m.sessionSel >= 0 && m.sessionSel < len(all) && all[m.sessionSel].paneID != "" {
		it := all[m.sessionSel]
		notes = append(notes, " "+st.muted(runewidth.Truncate("for #"+it.num+" "+it.label, w-1, "…")))
	}
	if m.tab == 0 && m.sel >= 0 && m.sel < len(m.items) && m.items[m.sel].bound.in {
		notes = append(notes, " "+menuBoundaryDetail(st, m.items[m.sel], m.motion, w-1))
	}
	reserve += len(notes)
	body := h - reserve - take

	// The lines of handed-off work come out of the rows to spare before any blank row does; a
	// list that fills its space shows none.
	spare := body - max(len(m.items), 1)
	subs, subCount, subsCut := m.subLines(st, w, max(spare, 0))
	spare -= subCount
	// The blank rows, while the rows fit beside them: first the one above the rows, then the one
	// under the limits, then the one under the heading.
	blank := func(wanted bool) bool {
		if wanted && spare > 0 {
			spare--
			body--
			return true
		}
		return false
	}
	aboveRows := blank(true)
	underLimits := blank(len(limits) > 0)
	underHeading := blank(len(notes) > 0)

	var lay menuLayout
	add := func(lines ...string) {
		for _, line := range lines {
			lay.lines, lay.hits = append(lay.lines, line), append(lay.hits, menuHit{row: -1})
		}
	}
	add(limits...)
	if underLimits {
		add("")
	}
	add(ansix.Truncate(heading, w, "…"))
	if underHeading {
		add("")
	}
	add(notes...)
	if aboveRows {
		add("")
	}
	if len(m.items) == 0 {
		empty := " no sessions yet"
		if m.filter != "" {
			empty = " no session matches"
		}
		add(st.muted(empty))
	}
	// A blank row between two rows too, where every row fits that way after the blank rows above:
	// the list is never cut to make room for it.
	spaced := len(m.items) > 1 && 2*len(m.items)-1+subCount <= body
	m.closeStops = closeStops(all, m.sessionSel)
	rows, hits, cut := m.listRows(st, w, body, spaced, subs)
	lay.lines, lay.hits = append(lay.lines, rows...), append(lay.hits, hits...)
	lay.rowsCut, lay.subsCut = cut, subsCut
	return lay
}

// listRows is the tab's rows that fit in body rows, around the selection, with a marker for what
// is above or below; spaced puts a blank row between two rows.
func (m menuModel) listRows(st gateStyle, w, body int, spaced bool, subs map[int][]string) (out []string, hits []menuHit, cut bool) {
	start, end := 0, len(m.items)
	if len(m.items) > body {
		cut = true
		for markers := 1; markers <= 2; markers++ {
			// At least one item row: menuWindow gives back the whole list when it has none to fill.
			start, end = menuWindow(m.items, m.sel, max(body-markers, 1)+3) // menuWindow keeps 3 rows back itself
			drawn := 0
			if start > 0 {
				drawn++
			}
			if end < len(m.items) {
				drawn++
			}
			if drawn <= markers {
				break
			}
		}
	}
	add := func(hit menuHit, lines ...string) {
		for _, line := range lines {
			out, hits = append(out, line), append(hits, hit)
		}
	}
	if start > 0 {
		add(menuHit{row: -1}, st.faint("  ↑ more"))
	}
	t := menuTableFor(m.items, w)
	for i := start; i < end; i++ {
		if spaced && i > start {
			add(menuHit{row: -1}, "")
		}
		add(menuHit{row: i}, menuRowIn(st, m.closeLabel(m.items[i]), i == m.sel, i == m.armed, t, w, m.motion))
		add(menuHit{row: i, subs: true}, subs[i]...)
	}
	if end < len(m.items) {
		add(menuHit{row: -1}, st.faint("  ↓ more"))
	}
	return out, hits, cut
}
