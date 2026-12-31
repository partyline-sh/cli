package main

import (
	"strings"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
)

// The accounts' limits as a table, the same on the menu and the Usage screen: a heading and a row
// per account, each column starting at the same cell in every row.

const (
	limitsMeterW = 15 // quotaMeter: ten cells of bar and " 100%"
	limitsResetW = 9  // "Mon 15:04"
)

// limitsGap is the space between the table's columns: three cells, two where w has no room.
func limitsGap(labelW, w int) int {
	if labelW+2*limitsMeterW+limitsResetW+3*3 <= w {
		return 3
	}
	return 2
}

// limitsTable is the heading and one row per account, w cells wide at most.
func limitsTable(st gateStyle, limits menuQuota, now time.Time, w int) []string {
	if len(limits) == 0 {
		return nil
	}
	labelW := 8
	for _, r := range limits {
		labelW = max(labelW, min(24, ansix.StringWidth(r.Label)))
	}
	gap := limitsGap(labelW, w)
	labelW = min(labelW, max(8, w-2*limitsMeterW-limitsResetW-3*gap))
	sp := strings.Repeat(" ", gap)
	head := st.section(menuCell("Limits", labelW)) + sp + st.muted(menuCell("week left", limitsMeterW)+sp+menuCell("resets", limitsResetW)+sp+"5-hour left")
	out := []string{ansix.Truncate(head, w, "…")}
	for _, r := range limits {
		out = append(out, ansix.Truncate(r.line(st, now, labelW, gap), w, "…"))
	}
	return out
}

// line is one account's row: its week left, when the week resets, and its 5-hour window left.
func (r accountReading) line(st gateStyle, now time.Time, labelW, gap int) string {
	sp := strings.Repeat(" ", gap)
	week, hasWeek := quotaRemaining(r.Quota.Week, now)
	five, hasFive := quotaRemaining(r.Quota.Five, now)
	label := st.text(menuCell(r.Label, labelW)) + sp
	if !hasWeek && !hasFive {
		// Nothing has ever been read for this account. Claude reports only through a session
		// opened or resumed since the meter existed, so say what starts it rather than "waiting",
		// which reads as if a number were on its way.
		if r.Quota.At.IsZero() {
			return label + st.faint("no reading yet · open or resume a session to start")
		}
		return label + st.faint("waiting for a reading")
	}
	weekly, reset := st.faint(menuCell("—", limitsMeterW)), "—"
	if hasWeek {
		weekly = quotaMeter(st, week)
		if r.Quota.Week.Reset > 0 {
			reset = time.Unix(r.Quota.Week.Reset, 0).Local().Format("Mon 15:04")
		}
	}
	// A reading that has a week and no 5-hour window is a plan without one (they differ by plan),
	// not a number still to come: "waiting" there never ends.
	short := st.faint("no 5-hour limit")
	if hasFive {
		short = quotaMeter(st, five)
	}
	return label + weekly + sp + st.muted(menuCell(reset, limitsResetW)) + sp + short
}
