package main

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	"strings"
)

func (m jobsTabModel) designedRunsView() tea.View {
	width := max(1, m.w-4)
	header := []string{m.ink("☎ jobs", m.theme.Focus) + "  " + m.tabs(), m.muted(fmt.Sprintf("RUNS · page %d", len(m.cursors)+1))}
	lines := []string{m.muted("WHEN             JOB             TOOK     RESULT        SLACK       SUMMARY")}
	room := max(1, m.h-len(header)-11)
	start := max(0, m.runSel-room+1)
	for i := start; i < len(m.runs) && i < start+room; i++ {
		r := m.runs[i]
		name := r.JobID
		for _, row := range m.rows {
			if row.Def.ID() == r.JobID {
				name = row.Def.Job.Name
				break
			}
		}
		prefix := "  "
		if i == m.runSel {
			prefix = m.ink("› ", m.theme.Focus)
		}
		color := m.theme.Success
		if r.Label() != "succeeded" {
			color = m.theme.Attention
		}
		summary := ""
		if r.Result != nil {
			summary = jobsPlain(r.Result.Summary)
		}
		line := prefix + jobsPad(r.Started.In(m.overviewNow().Location()).Format("Mon 15:04"), 15) + jobsPad(jobsPlain(name), 16) + jobsPad(jobsDetailDuration(r, m.overviewNow()), 9) + jobsPad(m.ink(jobsPlain(r.Label()), color), 14) + jobsPad(jobsPlain(r.DeliveryLabel()), 12) + summary
		lines = append(lines, jobsPad(line, max(1, width-4)))
	}
	if len(m.runs) == 0 {
		lines = append(lines, "No runs yet.")
	}
	body := strings.Split(m.panel("", lines, width, 0), "\n")
	if m.err != nil {
		body = append(body, m.ink("Error: "+jobsPlain(m.err.Error()), m.theme.Danger))
	}
	return m.screenView(header, body, []string{"↑↓/jk select · enter open · pgup/pgdown pages", "1/2/3 tabs · esc back · q close"})
}
