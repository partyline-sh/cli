package main

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// listBody is the menu between the shared header and the keys, for a window h rows under the
// header and w cells wide: the limits, the heading, the lines about the list and the rows. A blank
// row separates those blocks while every row still fits, and two rows too while every row fits
// that way; a short window gives up the blank rows before it gives up a single row, and a list that does not fit then gives up one row per ↑/↓
// more marker it shows. m.items, m.sel and m.armed are the tab's own.
func (m menuModel) listBody(st gateStyle, all []tmuxMenuItem, w, h int) []string {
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
		notes = append(notes, ansix.Truncate(" "+st.key(menuWebPageKey, "web page: usage in your browser"), w, "…"))
	}
	if m.tab == 1 && m.sessionSel >= 0 && m.sessionSel < len(all) && all[m.sessionSel].paneID != "" {
		it := all[m.sessionSel]
		notes = append(notes, " "+st.muted(runewidth.Truncate("for #"+it.num+" "+it.label, w-1, "…")))
	}
	if m.tab == 0 && m.sel >= 0 && m.sel < len(m.items) && m.items[m.sel].bound.in {
		notes = append(notes, " "+menuBoundaryDetail(st, m.items[m.sel], m.motion, w-1))
	}
	reserve += len(notes)
	body := h - reserve

	// The blank rows, while the rows fit beside them: first the one above the rows, then the one
	// under the limits, then the one under the heading.
	spare := body - max(len(m.items), 1)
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

	var out []string
	out = append(out, limits...)
	if underLimits {
		out = append(out, "")
	}
	out = append(out, ansix.Truncate(heading, w, "…"))
	if underHeading {
		out = append(out, "")
	}
	out = append(out, notes...)
	if aboveRows {
		out = append(out, "")
	}
	if len(m.items) == 0 {
		empty := " no sessions yet"
		if m.filter != "" {
			empty = " no session matches"
		}
		out = append(out, st.muted(empty))
	}
	// A blank row between two rows too, where every row fits that way after the blank rows above:
	// the list is never cut to make room for it.
	spaced := len(m.items) > 1 && 2*len(m.items)-1 <= body
	return append(out, m.listRows(st, w, body, spaced)...)
}

// listRows is the tab's rows that fit in body rows, around the selection, with a marker for what
// is above or below; spaced puts a blank row between two rows.
func (m menuModel) listRows(st gateStyle, w, body int, spaced bool) []string {
	start, end := 0, len(m.items)
	if len(m.items) > body {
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
	var out []string
	if start > 0 {
		out = append(out, st.faint("  ↑ more"))
	}
	t := menuTableFor(m.items, w)
	for i := start; i < end; i++ {
		if spaced && i > start {
			out = append(out, "")
		}
		out = append(out, menuRowIn(st, m.items[i], i == m.sel, i == m.armed, t, w, m.motion))
	}
	if end < len(m.items) {
		out = append(out, st.faint("  ↓ more"))
	}
	return out
}
