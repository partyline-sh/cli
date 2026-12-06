package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

type jobsScheduleCell struct {
	at   time.Time
	text string
	run  *jobs.Run
}

// Dates are civil dates in the job's zone. AddDate keeps week navigation stable
// across daylight saving transitions; schedule instants come only from the watcher.
func (m jobsTabModel) scheduleStart(r jobRow) time.Time {
	now := m.overviewNow().In(time.Local)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, jobsLocation(r)).AddDate(0, 0, 7*m.scheduleWeek)
}
func jobsScheduleBlocked(r jobRow) string {
	if len(r.Problems) > 0 {
		return strings.Join(r.Problems, "; ")
	}
	if r.Paused {
		return "paused / skipped"
	}
	if !r.Approved {
		return "needs re-approval"
	}
	if jobsLockedTerminal(r) != nil {
		return jobsBlockedUntilAccepted
	}
	if r.Def.Coordination.Mode == jobs.ModeCoordinated {
		return "coordinated mode: watcher does not dispatch"
	}
	return ""
}
func (m jobsTabModel) scheduleCells(r jobRow) [7][]jobsScheduleCell {
	var cells [7][]jobsScheduleCell
	start := m.scheduleStart(r)
	end := start.AddDate(0, 0, 7)
	add := func(c jobsScheduleCell) {
		local := c.at.In(start.Location())
		for d := 0; d < 7; d++ {
			if !local.Before(start.AddDate(0, 0, d)) && local.Before(start.AddDate(0, 0, d+1)) {
				cells[d] = append(cells[d], c)
				break
			}
		}
	}
	occupied := map[string]bool{}
	for _, run := range jobsRowHistory(r) {
		at := run.Started
		if strings.HasPrefix(run.Slot, "schedule ") {
			if slot, err := time.Parse(time.RFC3339, strings.TrimPrefix(run.Slot, "schedule ")); err == nil {
				if run.State == jobs.Missed {
					at = slot
				}
				occupied[run.Slot] = true
			}
		}
		if at.Before(start) || !at.Before(end) {
			continue
		}
		mark := string(run.State)
		switch run.State {
		case jobs.Succeeded:
			mark = "✓"
		case jobs.Failed:
			mark = "✗"
		case jobs.Missed:
			mark = "missed"
		}
		text := at.In(start.Location()).Format("15:04 MST") + " " + mark
		if run.State != jobs.Missed && !run.Ended.IsZero() {
			elapsed := run.Ended.Sub(run.Started)
			if elapsed < 0 {
				elapsed = 0
			}
			text += " " + jobsElapsed(elapsed)
		}
		copyRun := run
		add(jobsScheduleCell{at: at, text: text, run: &copyRun})
	}
	j := r.Def.Job
	if j.On.Event != "" {
		for d := range cells {
			sort.SliceStable(cells[d], func(i, j int) bool { return cells[d][i].at.Before(cells[d][j].at) })
			cells[d] = append(cells[d], jobsScheduleCell{text: "when " + j.On.Event})
		}
		return cells
	}
	// No synthetic past misses: only persisted watcher records establish a miss.
	after := start.Add(-time.Nanosecond)
	if after.Before(m.overviewNow()) {
		after = m.overviewNow()
	}
	for _, slot := range jobsScheduleRuns(j.On.Schedule, r.Def.Coordination.TZ, after, end, 0) {
		if occupied[jobsSlot(slot)] {
			continue
		}
		text := slot.Format("15:04 MST")
		if reason := jobsScheduleBlocked(r); reason != "" {
			text += " " + reason
		}
		add(jobsScheduleCell{at: slot, text: text})
	}
	for d := range cells {
		sort.SliceStable(cells[d], func(i, j int) bool { return cells[d][i].at.Before(cells[d][j].at) })
	}
	return cells
}
func (m jobsTabModel) scheduleKey(key string) (tea.Model, tea.Cmd) {
	if key == "[" || key == "]" || key == "t" || key == "left" || key == "right" || key == "up" || key == "down" || key == "j" || key == "k" {
		m.scheduleEntry = 0
		m.schedulePages = nil
	}
	switch key {
	case "esc":
		m.tab = 0
		m.scroll = 0
	case "[":
		m.scheduleWeek--
		m.scroll = -1
	case "]":
		m.scheduleWeek++
		m.scroll = -1
	case "t":
		m.scheduleWeek = 0
		m.scheduleDay = 0
		m.scroll = -1
	case "left":
		m.scheduleDay = max(0, m.scheduleDay-1)
		m.scroll = -1
	case "right":
		m.scheduleDay = min(6, m.scheduleDay+1)
		m.scroll = -1
	case "up", "k":
		m.sel = max(0, m.sel-1)
		m.scroll = -1
	case "down", "j":
		m.sel = min(max(0, len(m.rows)-1), m.sel+1)
		m.scroll = -1
	case "pgdown", "pgup":
		lines, body, selected := m.scheduleLayout()
		room := max(1, m.h-4-len(lines))
		offset := m.scheduleOffset(selected, len(body), room)
		if key == "pgdown" {
			m.schedulePages = append(m.schedulePages, offset)
			m.scroll = min(offset+room, max(0, len(body)-room))
		} else {
			if len(m.schedulePages) > 0 {
				m.scroll = m.schedulePages[len(m.schedulePages)-1]
				m.schedulePages = m.schedulePages[:len(m.schedulePages)-1]
			} else {
				m.scroll = max(0, offset-room)
			}
		}
	case "e", "p":
		cmd, _ := m.actionKey(key)
		return m, cmd
	case "tab", "shift+tab":
		if len(m.rows) > 0 {
			m.scroll = -1
			cells := m.scheduleCells(m.rows[m.sel])
			n := len(cells[m.scheduleDay])
			if n > 0 {
				delta := 1
				if key == "shift+tab" {
					delta = -1
				}
				m.scheduleEntry = (m.scheduleEntry + delta + n) % n
			}
		}
	case "enter":
		if len(m.rows) > 0 {
			cells := m.scheduleCells(m.rows[m.sel])
			cell := cells[m.scheduleDay]
			if len(cell) > 0 {
				c := cell[min(m.scheduleEntry, len(cell)-1)]
				if c.run != nil {
					m.openRun(*c.run, 0)
					m.generation++
					m.loading = true
					return m, m.load()
				}
			}
		}
	}
	return m, nil
}
func (m jobsTabModel) schedulePanels() []string {
	out := []string{"NEXT UP"}
	type upcoming struct {
		at  time.Time
		row jobRow
	}
	var next []upcoming
	for _, r := range m.rows {
		at := m.overviewNow()
		for i := 0; i < 3; i++ {
			at = nextJobsRun(r.Def.Job.On.Schedule, r.Def.Coordination.TZ, at)
			if at.IsZero() {
				break
			}
			next = append(next, upcoming{at, r})
		}
	}
	sort.SliceStable(next, func(i, j int) bool { return next[i].at.Before(next[j].at) })
	for _, n := range next[:min(3, len(next))] {
		line := jobsText(n.row.Def.Job.Name) + " " + n.at.Format("Mon 15:04 MST")
		if reason := jobsScheduleBlocked(n.row); reason != "" {
			line += " · won't start: " + jobsPlain(reason)
		}
		out = append(out, line)
	}
	if len(next) == 0 {
		out = append(out, "No scheduled runs.")
	}
	if len(m.rows) == 0 {
		return out
	}
	r := m.rows[m.sel]
	j := r.Def.Job
	out = append(out, "IF THE MAC IS ASLEEP")
	if j.On.Event != "" {
		out = append(out, "Event jobs have no scheduled catch-up.")
	} else {
		window := j.Catchup
		if window == "" {
			window = "6h"
		}
		if duration, err := time.ParseDuration(window); err == nil {
			if duration == 0 {
				window = "0 seconds"
			} else {
				var parts []string
				for _, unit := range []struct {
					d    time.Duration
					name string
				}{{time.Hour, "hour"}, {time.Minute, "minute"}, {time.Second, "second"}} {
					n := duration / unit.d
					if n > 0 {
						name := unit.name
						if n != 1 {
							name += "s"
						}
						parts = append(parts, fmt.Sprintf("%d %s", n, name))
						duration %= unit.d
					}
				}
				if len(parts) > 0 {
					window = strings.Join(parts, " ")
				}
			}
		}
		if window == "0 seconds" {
			out = append(out, "No catch-up: slots missed while asleep stay missed.")
		} else {
			out = append(out, "Approved, unpaused jobs run only the latest slot on wake if less than "+jobsText(window)+" late; older slots are missed. A held lock also misses the slot.")
		}
	}
	out = append(out, "SCHEDULE · "+jobsText(j.Name), jobsText(jobsWhen(j))+" · cron "+jobsText(j.On.Schedule))
	at := m.overviewNow()
	for i := 0; i < 3; i++ {
		at = nextJobsRun(j.On.Schedule, r.Def.Coordination.TZ, at)
		if at.IsZero() {
			break
		}
		out = append(out, at.Format("Mon Jan 02 15:04 MST"))
	}
	out = append(out, "Changing the schedule needs re-approval.")
	return out
}
func (m jobsTabModel) scheduleLayout() (lines, body []string, selectedOffset int) {
	width := max(1, m.w-4)
	lines = []string{m.ink("☎ jobs", m.theme.Focus) + "  " + m.tabs()}
	// Job times and dates are local to each row; note differences even when today's
	// UTC offset happens to match, since future daylight saving rules may differ.
	macTZ := m.macTZ
	if macTZ == "" {
		macTZ = time.Local.String()
	}
	zoneNote := "Times in each job's timezone"
	for _, r := range m.rows {
		if r.Def.Coordination.TZ != "" && jobsLocation(r).String() != macTZ {
			zoneNote += " · differs from Mac (" + m.overviewNow().In(time.Local).Format("MST") + ")"
			break
		}
	}
	lines = append(lines, m.muted(zoneNote))
	start := m.scheduleStart(jobRow{})
	lines = append(lines, fmt.Sprintf("Schedule · %s – %s", start.Format("Jan 02"), start.AddDate(0, 0, 6).Format("Jan 02")))
	nameWidth := max(9, min(20, width/6))
	cellWidth := max(1, (width-nameWidth-9)/7)
	pad := func(s string, w int) string {
		s = ansix.Truncate(s, w, "…")
		return s + strings.Repeat(" ", max(0, w-ansix.StringWidth(s)))
	}
	rule := m.ink("│", m.theme.Rule)
	header := rule + pad("JOB / ZONE", nameWidth) + rule
	for d := 0; d < 7; d++ {
		label := start.AddDate(0, 0, d).Format("Mon 02")
		if m.scheduleWeek == 0 && d == 0 {
			label = "*" + label
		}
		header += m.muted(pad(label, cellWidth)) + rule
	}
	lines = append(lines, m.ink("✓ success", m.theme.Success)+m.muted(" · ")+m.ink("✗ failed", m.theme.Danger)+m.muted(" · missed · paused/skipped · * today"), m.ink(strings.Repeat("─", ansix.StringWidth(header)), m.theme.Rule), header)
	for i, r := range m.rows {
		cells := m.scheduleCells(r)
		var wrapped [7][]string
		var colors [7][]string
		height := 2
		selectedLine := 0
		for d := 0; d < 7; d++ {
			for entry, c := range cells[d] {
				text := jobsPlain(jobsCalendarLabel(r, c, d))
				if text == "" {
					continue
				}
				color := m.theme.Gemini
				if c.run != nil {
					color = m.theme.Success
					if c.run.State != jobs.Succeeded {
						color = m.theme.Attention
					}
				} else if jobsScheduleBlocked(r) != "" {
					color = m.theme.Attention
				}
				if i == m.sel && d == m.scheduleDay && entry == min(m.scheduleEntry, len(cells[d])-1) {
					selectedLine = len(wrapped[d])
					text = ">" + text
				}
				part := strings.Split(ansix.Wrap(text, max(1, cellWidth-1), ""), "\n")
				wrapped[d] = append(wrapped[d], part...)
				for range part {
					colors[d] = append(colors[d], color)
				}
			}
			height = max(height, len(wrapped[d]))
		}
		if i == m.sel {
			selectedOffset = len(body) + selectedLine
		}
		for line := 0; line < height; line++ {
			name := ""
			if line == 0 {
				name = jobsText(r.Def.Job.Name)
				if i == m.sel {
					name = ">" + name
				}
			}
			if line == 1 {
				name = m.scheduleStart(r).Format("MST")
				if r.Paused {
					name += " · paused"
				}
			}
			text := rule + pad(m.strong(name), nameWidth) + rule
			for d := 0; d < 7; d++ {
				value := ""
				if line < len(wrapped[d]) {
					value = wrapped[d][line]
				}
				style := lipgloss.NewStyle().Foreground(lipgloss.Color(m.theme.Muted))
				if line < len(colors[d]) {
					style = style.Foreground(lipgloss.Color(colors[d][line]))
				}
				if i == m.sel && d == m.scheduleDay {
					style = style.Background(lipgloss.Color(m.theme.Raised)).Bold(true)
				}
				value = style.Render(pad(value, cellWidth))
				text += value + rule
			}
			body = append(body, text)
		}
		body = append(body, m.ink(strings.Repeat("─", ansix.StringWidth(header)), m.theme.Rule))
	}
	if len(m.rows) == 0 {
		body = append(body, "No jobs registered.")
	}
	if len(m.rows) > 0 {
		r := m.rows[m.sel]
		cells := m.scheduleCells(r)
		cell := cells[m.scheduleDay]
		if len(cell) > 0 {
			c := cell[min(m.scheduleEntry, len(cell)-1)]
			detail := "CELL · " + jobsText(r.Def.Job.Name) + " · " + m.scheduleStart(r).AddDate(0, 0, m.scheduleDay).Format("Jan 02") + " · " + jobsPlain(c.text)
			body = append(body, strings.Split(ansix.Wrap(detail, width, ""), "\n")...)
		}
	}
	body = append(body, "")
	body = append(body, m.designedSchedulePanels(width)...)
	if m.err != nil {
		body = append([]string{"Error: " + jobsPlain(m.err.Error())}, body...)
	}
	if m.notice != "" {
		body = append([]string{jobsPlain(m.notice)}, body...)
	}
	return lines, body, selectedOffset
}
func (m jobsTabModel) scheduleOffset(selected, count, room int) int {
	off := m.scroll
	if off < 0 {
		off = 0
		if selected >= room {
			off = selected
		}
	}
	return min(off, max(0, count-room))
}
func (m jobsTabModel) scheduleView() tea.View {
	lines, body, selected := m.scheduleLayout()
	width := max(1, m.w-4)
	room := max(0, m.h-4-len(lines))
	off := m.scheduleOffset(selected, len(body), room)
	for i := off; i < len(body) && i < off+room; i++ {
		lines = append(lines, body[i])
	}
	for len(lines) < m.h-4 {
		lines = append(lines, "")
	}
	lines = append(lines, m.footer("[/] week · t today · arrows cells · tab slot · enter open"), m.footer("e edit · p pause · pgup/pgdown scroll · 1/2/3 tabs · esc back · q close"))
	for i := range lines {
		lines[i] = ansix.Truncate(lines[i], width, "…")
	}
	return m.frame(lines)
}
