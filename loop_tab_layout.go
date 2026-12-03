package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// The board's geometry, shared by what it draws and where clicks land.

const (
	tabCardRows   = 4               // the title on two lines, where it stands, then its id and repository
	tabCardPitch  = tabCardRows + 1 // and the blank row between cards
	tabBoardTop   = 5               // the column names: padding, three heading rows and a rule
	tabBoardCards = tabBoardTop + 2 // after the names and the "↑ n more" row
)

// boardFooter is the key line, wrapped, so the cards know what room it leaves.
func (m tabModel) boardFooter() []string {
	w := max(m.w-4, 1)
	if m.searching {
		return jobsWrap([]string{"/" + termSafe(m.search) + "▏  enter keeps the search · esc clears it"}, w)
	}
	if m.deleteNote != "" {
		return jobsWrap([]string{m.deleteNote}, w)
	}
	footer := "←→ columns · ↑↓ cards · pgup/pgdn page · home/end first/last · enter open · / search · o older · e edit · tab contractors · r repo · s stop · d delete · , settings · esc back"
	if m.older {
		footer = strings.Replace(footer, "o older", "o last 3 days", 1)
	}
	if m.search != "" {
		footer = strings.Replace(footer, "esc back", "esc clear search", 1)
	}
	return jobsWrap([]string{footer}, w)
}

// visibleCards is how many whole cards fit in a column.
func (m tabModel) visibleCards() int {
	room := m.h - tabBoardCards - len(m.boardFooter()) - 3 // "↓ n more", the rule and the padding
	return max(1, (room+1)/tabCardPitch)
}

// columnTop is the first card drawn in a column: the window that holds the selected one.
func (m tabModel) columnTop(sec tabSection, rowCount int) int {
	last := min(m.positions[sec], rowCount-1)
	return max(0, last-m.visibleCards()+1)
}

func (m tabModel) columnLayout() (first, count, width int) {
	first, count = m.visibleColumns()
	if m.w < 80 {
		first, count = int(m.col), 1
	}
	return first, count, max((max(m.w-4, 1)-count+1)/count, 4)
}

// columnAt is the column under x; ok is false in the margins and the gaps between columns.
func (m tabModel) columnAt(x int) (tabSection, bool) {
	first, count, cw := m.columnLayout()
	if x < tabMouseLeftX {
		return 0, false
	}
	n := (x - tabMouseLeftX) / (cw + 1)
	if n >= count || (x-tabMouseLeftX)%(cw+1) == cw {
		return 0, false
	}
	return tabSection(first + n), true
}

// boardColumn draws one column: its name and place, then whole cards between "more" rows.
func (m tabModel) boardColumn(j jobsTabModel, sec tabSection, w int) string {
	in := m.columnRows(sec)
	name := j.strong(tabSectionNames[sec])
	if sec == m.col {
		name = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(j.theme.Focus)).Render(tabSectionNames[sec])
	}
	place := fmt.Sprintf(" %d", len(in))
	if sec == m.col && len(in) > 0 {
		place = fmt.Sprintf(" %d of %d", m.positions[sec]+1, len(in))
	}
	start := m.columnTop(sec, len(in))
	end := min(len(in), start+m.visibleCards())
	above, below := "", ""
	if start > 0 {
		above = fmt.Sprintf("↑ %d more", start)
	}
	if end < len(in) {
		below = fmt.Sprintf("↓ %d more", len(in)-end)
	}
	lines := []string{name + j.muted(place), j.muted(above)}
	for n, i := range in[start:end] {
		if n > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, m.boardCard(j, m.rows[i], i == m.sel && sec == m.col, w)...)
	}
	if len(in) == 0 {
		lines = append(lines, j.muted("Nothing here."))
	}
	lines = append(lines, j.muted(below))
	for i, line := range lines {
		lines[i] = jobsPad(line, w)
	}
	return strings.Join(lines, "\n")
}

// boardCard is a card: a bar in its state's color, its title, where it stands, and which loop it is.
func (m tabModel) boardCard(j jobsTabModel, r tabRow, selected bool, w int) []string {
	state, label, color := tabCardState(j, r)
	inner := max(w-3, 1) // the bar and a space each side
	id := termSafe(r.RunID)
	if id == "" {
		id = fmt.Sprintf("%s-%d", r.BatchID, r.PlanStep)
	}
	title := tabWrap(termSafe(r.Title), inner, 2)
	meta := j.ink(label, color) + j.muted(" "+tabCardNote(j, r, inner))
	if state == "working" {
		meta = j.ink(m.motion.signal(state, m.frame), color) + j.muted(" "+tabCardNote(j, r, inner))
	}
	where := id
	if r.Repo != "" {
		where += " · " + termSafe(r.Repo)
	}
	bg, bar := j.theme.Surface, color
	if selected {
		bg, bar = j.theme.Raised, j.theme.Focus
	}
	text := j.ink
	head := func(s string) string { return text(s, j.theme.Text) }
	if selected {
		head = j.strong
	}
	var out []string
	base := ansix.Style{}.BackgroundColor(lipgloss.Color(bg)).String()
	for _, line := range []string{head(title[0]), head(title[1]), meta, j.muted(where)} {
		row := j.ink("▌", bar) + " " + jobsPad(line, inner) + " "
		// Each styled run ends in a full reset; put the card's background back after it.
		out = append(out, base+strings.ReplaceAll(row, ansix.ResetStyle, ansix.ResetStyle+base)+ansix.ResetStyle)
	}
	return out
}

// tabCardState is a card's activity state, its word and that word's color.
func tabCardState(j jobsTabModel, r tabRow) (state, label, color string) {
	switch r.Section {
	case tabNeedsYou:
		return "waiting", "needs you", j.theme.Warning
	case tabPlanned:
		return "idle", "queued", j.theme.Faint
	case tabDone:
		switch r.State {
		case loopFailed:
			return "failed", "failed", j.theme.Danger
		case loopStopped:
			return "idle", "stopped", j.theme.Faint
		}
		return "done", "done", j.theme.Success
	}
	if r.State == loopPaused {
		return "waiting", "paused", j.theme.Warning
	}
	return "working", "working", j.theme.Focus
}

// tabCardNote is the short part after the state: what is happening, or how the work ended.
func tabCardNote(j jobsTabModel, r tabRow, w int) string {
	switch {
	case r.Section == tabPlanned:
		return r.Batch
	case r.Section == tabDone && r.PR > 0:
		s := fmt.Sprintf("PR #%d", r.PR)
		if r.CI != "" {
			s += " CI " + r.CI
		}
		return s
	case r.Section == tabDone:
		return tabAge(r.Age) + " ago"
	}
	return ansix.Strip(tabStateLine(gateStyle{j.theme}, r, w))
}

// matchesSearch: every word is somewhere on the card, in any case.
func (r tabRow) matchesSearch(search string) bool {
	hay := strings.ToLower(strings.Join([]string{r.Title, r.RunID, r.BatchID, r.Repo, r.State, r.Goal}, "\n"))
	for _, word := range strings.Fields(strings.ToLower(search)) {
		if !strings.Contains(hay, word) {
			return false
		}
	}
	return true
}

// searchKey takes a key while the search line is open.
func (m tabModel) searchKey(key, text string) tabModel {
	switch key {
	case "enter":
		m.searching = false
	case "esc":
		m.searching, m.search = false, ""
	case "backspace":
		if r := []rune(m.search); len(r) > 0 {
			m.search = string(r[:len(r)-1])
		}
	case "ctrl+u":
		m.search = ""
	default:
		m.search += text
	}
	m.load()
	m.positions = [5]int{}
	m.selectCard()
	// Show a match: the first column that has one when this one has none.
	for sec := tabNeedsYou; m.sel < 0 && m.search != "" && sec <= tabDone; sec++ {
		if len(m.columnRows(sec)) > 0 {
			m.col = sec
			m.selectCard()
		}
	}
	return m
}
