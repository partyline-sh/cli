package main

import (
	"partyline.sh/partyline/internal/jobs"
	"strings"
)

// Calendar labels are compact; the selected cell and the panels below retain
// the full timezone and reason. The underlying slot records are unchanged.
func jobsCalendarLabel(r jobRow, c jobsScheduleCell, day int) string {
	if c.at.IsZero() {
		if day == 0 {
			return "on " + r.Def.Job.On.Event
		}
		return ""
	}
	if c.run == nil {
		if r.Paused {
			return ""
		}
		return "▫ " + c.at.In(jobsLocation(r)).Format("15:04")
	}
	mark := "▲"
	switch c.run.State {
	case jobs.Succeeded:
		mark = "▪"
	case jobs.Failed, jobs.TimedOut:
		mark = "✗"
	case jobs.Missed:
		mark = "missed"
	}
	return mark + " " + c.at.In(jobsLocation(r)).Format("15:04")
}

func (m jobsTabModel) designedSchedulePanels(width int) []string {
	if m.w < 120 {
		lines := m.schedulePanels()
		for i, s := range lines {
			lines[i] = m.muted(jobsPlain(s))
		}
		return jobsWrap(lines, width)
	}
	var titles []string
	var sections [][]string
	for _, s := range m.schedulePanels() {
		if s == "NEXT UP" || s == "IF THE MAC IS ASLEEP" || strings.HasPrefix(s, "SCHEDULE ·") {
			titles = append(titles, s)
			sections = append(sections, nil)
		} else if s == "Changing the schedule needs re-approval." {
			continue
		} else if len(sections) > 0 {
			i := len(sections) - 1
			sections[i] = append(sections[i], jobsPlain(s))
		}
	}
	var cards []string
	cardW := width
	if m.w >= 120 {
		cardW = (width - 4) / 3
	}
	for i, title := range titles {
		for j, s := range sections[i] {
			c := m.theme.Text
			if strings.Contains(s, "won't start") {
				c = m.theme.Attention
			}
			sections[i][j] = m.ink(s, c)
		}
		cards = append(cards, m.panel(jobsPlain(title), sections[i], cardW, 0))
	}
	if len(cards) == 0 {
		return nil
	}
	if m.w < 120 {
		return strings.Split(strings.Join(cards, "\n"), "\n")
	}
	out := cards[0]
	for _, card := range cards[1:] {
		out = strings.Join(jobsColumns(out, card), "\n")
	}
	return append(strings.Split(out, "\n"), m.muted("Changing the schedule needs re-approval."))
}
