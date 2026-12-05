package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

func (m jobsTabModel) designedLiveView() tea.View {
	width := max(1, m.w-4)
	d, known := m.liveJob()
	name := m.jobID
	if known {
		name = d.Job.Name
	}
	color := m.theme.Success
	if m.run.State.Terminal() {
		color = m.theme.Muted
	}
	header := []string{m.ink("☎ jobs", m.theme.Focus) + m.muted("  jobs › ") + m.strong(jobsPlain(name)) + m.muted(" › run "+jobsPlain(m.runID)),
		m.ink("● "+jobsPlain(m.run.Label()), color) + m.muted(" · time used ") + m.strong(jobsElapsed(m.runEnd().Sub(m.run.Started))+m.runBudget())}
	if left, right := header[0], header[1]; m.w >= 120 {
		header = []string{jobsPad(left, max(1, width-ansix.StringWidth(right))) + right}
	}
	body := m.phaseBoxes(width)
	body = append(body, "")
	room := max(4, m.h-len(header)-len(body)-7)
	if m.w >= 120 {
		rightW := max(34, width/3)
		leftW := width - rightW - 2
		events := m.activityLines(leftW - 4)
		left := m.panel(events[0], events[1:], leftW, room)
		var cards []string
		var title string
		var section []string
		flush := func() {
			if title != "" {
				cards = append(cards, m.panel(title, section, rightW, 0))
				title, section = "", nil
			}
		}
		for _, line := range append(m.runFacts(), "") {
			if line == "" {
				flush()
				continue
			}
			if title == "" {
				title = line
				continue
			}
			c := m.theme.Text
			if strings.HasPrefix(line, "can ") {
				c = m.theme.Success
			}
			if strings.HasPrefix(line, "cannot ") {
				c = m.theme.Danger
			}
			if strings.Contains(line, "Codex login") {
				c = m.theme.Attention
			}
			section = append(section, m.ink(line, c))
		}
		body = append(body, jobsColumns(left, strings.Join(cards, "\n"))...)
	} else {
		events := m.activityLines(width - 4)
		stack := strings.Split(m.panel(events[0], events[1:], width, 0), "\n")
		stack = append(stack, strings.Split(m.panel("RUN FACTS", m.runFacts(), width, 0), "\n")...)
		off := min(m.scroll, max(0, len(stack)-room))
		body = append(body, stack[off:min(len(stack), off+room)]...)
	}
	if m.err != nil {
		body = append([]string{m.ink("Error: "+jobsPlain(m.err.Error()), m.theme.Danger)}, body...)
	}
	if m.notice != "" {
		body = append(jobsWrap([]string{jobsPlain(m.notice)}, width), body...)
	}
	keys := "s stop · l raw log · f follow · w worktree · ↑↓ scroll"
	if m.run.State.Terminal() {
		keys = "l raw log · f follow · w worktree · ↑↓ scroll"
	}
	return m.screenView(header, body, []string{keys, "pgup/pgdown page · esc back · q close"})
}

func (m jobsTabModel) designedPhases(width int) []string {
	var boxes []string
	remaining := max(5, width-4)
	for i, name := range jobsPhaseNames {
		cell := remaining / (5 - i)
		remaining -= cell
		status, duration, color := "pending", "", m.theme.Muted
		for _, p := range m.run.Phases {
			if p.Name != name {
				continue
			}
			switch {
			case p.Note == "skipped":
				status = "skipped"
			case !p.EndedAt.IsZero():
				status, color = "done", m.theme.Success
			default:
				status, color = "current", m.theme.Success
			}
			if !p.StartedAt.IsZero() {
				end := p.EndedAt
				if end.IsZero() {
					end = m.runEnd()
				}
				duration = jobsElapsed(end.Sub(p.StartedAt))
			}
		}
		border := m.theme.Rule
		if status == "current" {
			border = m.theme.Success
		}
		label := m.strong(name)
		if status == "done" {
			label = m.ink("✓ "+name, color)
		}
		if status == "current" {
			label = m.ink("● "+name, color)
		}
		body := jobsWrap([]string{label, m.ink(strings.TrimSpace(status+" "+duration), color)}, max(1, cell-4))
		boxes = append(boxes, lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(border)).
			Background(lipgloss.Color(m.theme.Surface)).Padding(0, 1).Width(max(1, cell)).Render(strings.Join(body, "\n")))
	}
	return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, boxes[0], " ", boxes[1], " ", boxes[2], " ", boxes[3], " ", boxes[4]), "\n")
}
