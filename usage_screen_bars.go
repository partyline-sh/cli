package main

import (
	"fmt"
	"strings"
	"time"

	uitheme "partyline.sh/partyline/internal/theme"
)

// The Usage screen's bars: a bar per day for the last three, two or one weeks, and under them a
// bar per week for the last eight. Every bar has its figure beside it: its length is never the
// only way to read it.
//
// A bar is drawn in ▆, the lower three quarters of a cell, over a faint track of ▁ to the full
// width, so the bars of two rows never touch. The last cell of a bar is blended from the track's
// colour by the eighths of a cell it covers. Today's bar, and this week's, are in the accent; the
// days before are a softer tone of it, and Saturdays and Sundays softer again with a faint label.

const (
	usageBarGlyph   = "▆"
	usageTrackGlyph = "▁"
	usageDayLabel   = 10 // "Mon 03-02 "
	usageWeekLabel  = 13 // "02-25–03-03  "
)

// usageScreenHistory is how many days and weeks fit in rows: 21 days, else 14, else 7, each with
// the weeks under them when at least four of those fit beside the days, and without them when
// they do not.
func usageScreenHistory(rows int) (days, weeks int) {
	const weeksAround = 2 // the blank row above the weeks and their heading
	for _, d := range []int{21, 14, 7} {
		if 1+d+weeksAround+4 <= rows {
			return d, min(8, rows-1-d-weeksAround)
		}
	}
	for _, d := range []int{21, 14} {
		if 1+d <= rows {
			return d, 0
		}
	}
	return 7, 0
}

// usageBar is v of top drawn across n cells in colour c, on the track. scan is the cell of the
// track the indexing animation is on in this row (usage_screen_anim.go), -1 when none.
func usageBar(st gateStyle, n int, v, top int64, c string, scan int) string {
	eighths := 0
	if top > 0 && v > 0 {
		eighths = max(int(v*int64(n)*8/top), 1)
	}
	full, part := min(eighths/8, n), eighths%8
	bar := st.fg(c).Render(strings.Repeat(usageBarGlyph, full))
	used := full
	if part > 0 && used < n {
		// A cell that is partly covered is a blend of the track and the bar, never empty.
		bar += st.fg(uitheme.Mix(st.th.Rule, c, 0.25+0.75*float64(part)/8)).Render(usageBarGlyph)
		used++
	}
	return bar + usageTrack(st, used, n, scan)
}

// usageDayTone is the colour of a day's bar and the style of its label.
func usageDayTone(st gateStyle, key, today string) (bar string, label func(string) string) {
	t, err := time.Parse("2006-01-02", key)
	switch {
	case key == today:
		return st.th.Focus, func(s string) string { return st.fg(st.th.Text).Bold(true).Render(s) }
	case err == nil && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday):
		return uitheme.Mix(st.th.Surface, st.th.Focus, 0.4), st.faint
	}
	return uitheme.Mix(st.th.Surface, st.th.Focus, 0.7), st.muted
}

// usageHistoryRows are the day rows the bars are drawn from, newest first: the wider report when
// it has been read, else the week's.
func (m usageScreenModel) usageHistoryRows() []usageLine {
	if len(m.data.hist.Rows) >= len(m.data.day.Rows) {
		return m.data.hist.Rows
	}
	return m.data.day.Rows
}

// days is a bar per day for the last n days, newest first, w cells wide.
func (m usageScreenModel) days(st gateStyle, w, n int) []string {
	rows := m.usageHistoryRows()
	rows = rows[:min(n, len(rows))]
	out := []string{st.section("Per day") + st.faint("  fresh")}
	var top int64
	for _, d := range rows {
		if f := d.Tokens.fresh(); f > top {
			top = f
		}
	}
	bar := max(w-usageDayLabel-1-6, 1)
	today := m.data.day.Until
	for i, d := range rows {
		label := d.Key
		if t, err := time.Parse("2006-01-02", d.Key); err == nil {
			label = t.Format("Mon 01-02")
		}
		tone, paint := usageDayTone(st, d.Key, today)
		out = append(out, paint(menuCell(label, usageDayLabel))+usageBar(st, bar, d.Tokens.fresh(), top, tone, m.scan(i, bar))+" "+st.text(fmt.Sprintf("%6s", humanTokens(d.Tokens.fresh()))))
	}
	return out
}

// weeks is a bar per seven days for the last n of them, newest first, each labelled with its
// first and last day: the first is the same seven days as "Last 7 days" above.
func (m usageScreenModel) weeks(st gateStyle, w, n int) []string {
	rows := m.usageHistoryRows()
	n = min(n, len(rows)/7)
	if n == 0 {
		return nil
	}
	sums := make([]int64, n)
	var top int64
	for i := range sums {
		for _, d := range rows[7*i : 7*i+7] {
			sums[i] += d.Tokens.fresh()
		}
		if sums[i] > top {
			top = sums[i]
		}
	}
	out := []string{st.section(fmt.Sprintf("Last %d weeks", n)) + st.faint("  fresh, seven days each")}
	bar := max(w-usageWeekLabel-1-6, 1)
	for i, sum := range sums {
		label := usageShortDay(rows[7*i+6].Key) + "–" + usageShortDay(rows[7*i].Key)
		tone, paint := uitheme.Mix(st.th.Surface, st.th.Focus, 0.7), st.muted
		if i == 0 {
			tone, paint = st.th.Focus, func(s string) string { return st.fg(st.th.Text).Bold(true).Render(s) }
		}
		out = append(out, paint(menuCell(label, usageWeekLabel))+usageBar(st, bar, sum, top, tone, m.scan(i, bar))+" "+st.text(fmt.Sprintf("%6s", humanTokens(sum))))
	}
	return out
}

// usageShortDay is 2026-03-02 as 03-02.
func usageShortDay(key string) string {
	if t, err := time.Parse("2006-01-02", key); err == nil {
		return t.Format("01-02")
	}
	return key
}
