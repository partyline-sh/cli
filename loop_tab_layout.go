package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// The board's geometry, shared by what it draws and where clicks land.

const (
	tabCardRows  = 3               // the title, where it stands, then its id and repository
	tabCardPitch = tabCardRows + 1 // and the blank row between cards
)

// boardFooter is the board's own keys, wrapped between keys, so the cards know what room they
// leave. Search and esc are on the shared line under them.
func (m tabModel) boardFooter() []string {
	w := max(m.w-4, 1)
	if m.searching {
		return jobsWrap([]string{"/" + termSafe(m.search) + "▏  enter keeps the search"}, w)
	}
	if m.entry != nil {
		return jobsWrap([]string{m.entry.line()}, w)
	}
	if m.deleteNote != "" {
		return jobsWrap([]string{m.deleteNote}, w)
	}
	older := "o older"
	if m.older {
		older = "o last 3 days"
	}
	keys := []string{"←→ columns", "↑↓ cards", "pgup/pgdn page", "⏎ open", "a approve", "c continue", "e edit", "s stop", "d delete", older, "r repo", "tab contractors", ", settings", tabPhoneHint}
	if m.col == tabBacklog {
		keys = backlogKeys(older)
	}
	var lines []string
	line := ""
	for _, key := range keys {
		if line != "" && ansix.StringWidth(line)+3+ansix.StringWidth(key) > w {
			lines, line = append(lines, line), ""
		}
		if line != "" {
			line += "   "
		}
		line += key
	}
	return append(lines, line)
}

// visibleCards is how many whole cards fit in a column.
func (m tabModel) visibleCards() int {
	room := m.h - m.cardsY() - len(m.boardFooter()) - 3 // "↓ n more", the rule and the shared keys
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
	// The column you are in takes the accent; what needs you is in the warning colour wherever
	// you are, while there is any.
	colour := j.theme.Muted
	switch {
	case sec == tabNeedsYou && len(in) > 0:
		colour = j.theme.Warning
	case sec == m.col:
		colour = j.theme.Focus
	}
	name := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colour)).Render(strings.ToUpper(tabSectionNames[sec]))
	place := fmt.Sprintf("  %d", len(in))
	if sec == m.col && len(in) > 0 {
		place = fmt.Sprintf("  %d of %d", m.positions[sec]+1, len(in))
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
	if sec == tabBacklog && len(m.autoOn) > 0 {
		// Under the column's name: the repositories whose next item starts by itself.
		above = ansix.Truncate(strings.TrimPrefix(above+" · auto: "+termSafe(strings.Join(m.autoOn, ", ")), " · "), w, "…")
	}
	lines := []string{name + j.muted(place), j.muted(above)}
	for n, i := range in[start:end] {
		if n > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, m.boardCard(j, m.rows[i], i == m.sel && sec == m.col, w)...)
	}
	if len(in) == 0 && sec != tabBacklog { // an empty backlog is its header only: nothing waits
		lines = append(lines, j.muted("Nothing here."))
	}
	lines = append(lines, j.muted(below))
	for i, line := range lines {
		lines[i] = jobsPad(line, w)
	}
	return strings.Join(lines, "\n")
}

// boardCard is a card of three rows behind a bar in its state's color: its title, where it
// stands, and which loop it is.
func (m tabModel) boardCard(j jobsTabModel, r tabRow, selected bool, w int) []string {
	state, label, color := tabCardState(j, r)
	inner := max(w-3, 1) // the bar and a space each side
	id := termSafe(r.RunID)
	switch {
	case r.Backlog != "":
		id = termSafe(r.Backlog)
	case r.Section == tabBacklog:
		id = r.Detail // the unreadable file's card
	case id == "":
		id = fmt.Sprintf("%s-%d", r.BatchID, r.PlanStep)
	}
	title := ansix.Truncate(termSafe(r.Title), inner, "…")
	note := tabCardNote(j, r, inner)
	var meta string
	switch {
	case r.Section == tabNeedsYou:
		meta = j.ink(note, color) // its column says it needs you; the row says for what
	case state == "working":
		meta = j.ink(m.motion.signal(state, m.frame)+" "+note, color)
	case note == "":
		meta = j.ink(label, color)
	default:
		meta = j.ink(label, color) + j.muted(" · "+note)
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
	for _, line := range []string{head(title), meta, j.ink(where, j.theme.Faint)} {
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
	case tabBacklog:
		// What it is (idea, brief, batch of N) while it waits; where it is once that changes, first,
		// because a narrow card shows little more than its first word.
		switch {
		case r.Why != "":
			return "idle", r.Where, j.theme.Warning
		case r.Where != "waiting":
			return "idle", r.Where, j.theme.Muted
		}
		return "idle", r.Detail, j.theme.Muted
	case tabPlanned:
		return "idle", "queued", j.theme.Muted
	case tabDone:
		switch r.State {
		case loopFailed:
			return "failed", "failed", j.theme.Danger
		case loopStopped:
			return "idle", "stopped", j.theme.Faint
		}
		return "done", "✓ done", j.theme.Faint // finished: quiet beside the work still moving
	}
	if r.State == loopPaused {
		return "waiting", "paused", j.theme.Warning
	}
	if !r.Reset.IsZero() {
		return "waiting", "paused by limit", j.theme.Success // still in progress: it resumes by itself
	}
	return "working", "working", j.theme.Success
}

// tabCardNote is the short part after the state: what is happening, or how the work ended.
func tabCardNote(j jobsTabModel, r tabRow, w int) string {
	switch {
	case r.Section == tabBacklog && r.Why != "":
		return termSafe(r.Why)
	case r.Section == tabBacklog && r.Where != "waiting":
		return r.Detail
	case r.Section == tabBacklog && r.Note != "":
		return r.Where + " · " + termSafe(r.Note)
	case r.Section == tabBacklog:
		return r.Where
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
	hay := strings.ToLower(strings.Join([]string{r.Title, r.RunID, r.BatchID, r.Backlog, r.Repo, r.State, r.Goal}, "\n"))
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
	m.positions = [tabSections]int{}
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
