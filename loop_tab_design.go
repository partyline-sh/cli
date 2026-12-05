package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// Reuse Jobs' terminal panels, badges and frame; no separate color system.
func (m tabModel) jobsBoardView() tea.View {
	j := jobsTabModel{w: m.w, h: m.h, theme: m.motion.theme()}
	w := max(1, m.w-4)
	status := m.watcherText
	if status == "" {
		status = "Loops"
	}
	title := j.ink("partyline", j.theme.Focus) + j.strong(" / Loops")
	filter := "all repositories"
	if m.repo != "" {
		filter = termSafe(m.repo)
	}
	if m.search != "" {
		filter = "search: " + termSafe(m.search) + " · " + filter
	}
	filter = ansix.Truncate(filter, max(1, w-24), "…")
	header := []string{jobsPad(title, max(1, w-len(status))) + j.muted(status), "", jobsPad(j.ink("Loops", j.theme.Focus)+j.muted("   Contractors"), max(1, w-lipgloss.Width(filter)-1)) + " " + j.muted(filter)}
	first, count, cw := m.columnLayout()
	var columns []string
	for c := first; c < first+count; c++ {
		columns = append(columns, m.boardColumn(j, tabSection(c), cw))
	}
	body := strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, interleaveColumns(columns)...), "\n")
	v := j.screenView(header, body, m.boardFooter())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.BackgroundColor = lipgloss.Color(j.theme.Ground)
	return v
}
