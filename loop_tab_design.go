package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// Reuse Jobs' terminal panels, badges and frame; no separate color system.
func (m tabModel) jobsBoardView() tea.View {
	keys := screenKeys{search: true, esc: "close"}
	if m.searching || m.search != "" {
		keys.esc = "clear"
	}
	j := m.jobsFrame(keys, !m.searching && m.entry == nil)
	w := max(1, m.w-4)
	status := m.boardFilter()
	if m.watcherText != "" {
		status = strings.TrimSpace(status + "   " + m.watcherText)
	}
	heading := m.tabHeading(gateStyle{j.theme})
	header := []string{heading + "      " + j.muted(ansix.Truncate(status, max(1, w-ansix.StringWidth(heading)-6), "…"))}
	first, count, cw := m.columnLayout()
	var columns []string
	for c := first; c < first+count; c++ {
		columns = append(columns, m.boardColumn(j, tabSection(c), cw))
	}
	body := strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, interleaveColumns(columns)...), "\n")
	v := j.screenView(header, body, m.boardFooter())
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// boardFilter says what the board is narrowed to: the search, and the repository once there is a
// choice of one to make or one is applied.
func (m tabModel) boardFilter() string {
	filter := ""
	if m.repo != "" {
		filter = termSafe(m.repo)
	} else if len(tabProjects(m.all)) > 1 {
		filter = "all repositories"
	}
	if m.search != "" {
		filter = strings.TrimSuffix("search: "+termSafe(m.search)+" · "+filter, " · ")
	}
	return filter
}
