package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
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
	header := []string{jobsPad(title, max(1, w-len(status))) + j.muted(status), "", jobsPad(j.ink("Loops", j.theme.Focus)+j.muted("   Contractors"), max(1, w-16)) + j.muted("all repositories")}
	a, b := (w-4)/3, (w-4)/3
	c := w - 4 - a - b
	summary := lipgloss.JoinHorizontal(lipgloss.Top, j.panel("NEEDS YOU", []string{j.strong(fmt.Sprint(len(m.columnRows(tabNeedsYou))))}, a, 4), "  ", j.panel("QUEUED", []string{j.strong(fmt.Sprint(len(m.columnRows(tabPlanned))))}, b, 4), "  ", j.panel("FINISHED", []string{j.strong(fmt.Sprint(len(m.columnRows(tabDone))))}, c, 4))
	body := append(strings.Split(summary, "\n"), "")
	if m.h < 30 || m.w < 80 {
		body = []string{j.muted(fmt.Sprintf("%d needs you · %d queued · %d done", len(m.columnRows(tabNeedsYou)), len(m.columnRows(tabPlanned)), len(m.columnRows(tabDone)))), ""}
	}
	first, count := m.visibleColumns()
	if m.w < 80 {
		first, count = int(m.col), 1
	}
	cw := max((w-count+1)/count, 4)
	room := max(m.h-m.cardsY()-4, 1)
	visible := max(1, (room+1)/10)
	var columns []string
	for section, name := range tabSectionNames {
		if section < first || section >= first+count {
			continue
		}
		sec := tabSection(section)
		in := m.columnRows(sec)
		lines := []string{j.strong(name) + j.muted(fmt.Sprintf(" %d", len(in))), ""}
		start := max(0, m.positions[sec]-visible+1)
		end := min(len(in), start+visible)
		for n, i := range in[start:end] {
			r := m.rows[i]
			id := termSafe(r.RunID)
			if id == "" {
				id = fmt.Sprintf("%s-%d", r.BatchID, r.PlanStep)
			}
			state := "idle"
			if sec == tabNeedsYou {
				state = "waiting"
			}
			if sec == tabInProgress || sec == tabInReview {
				state = "working"
			}
			if r.State == loopPRReady {
				state = "done"
			}
			if r.State == loopFailed {
				state = "failed"
			}
			content := []string{j.muted(m.motion.signal(state, m.frame) + " " + id)}
			content = append(content, tabWrap(termSafe(r.Title), max(1, cw-4), 3)...)
			label, color := "WORKING", j.theme.Focus
			switch sec {
			case tabNeedsYou:
				label, color = "NEEDS YOU", j.theme.Warning
			case tabPlanned:
				label, color = "QUEUED", j.theme.Faint
			case tabDone:
				label, color = "LOOP COMPLETE", j.theme.Success
				if r.State == loopFailed {
					label, color = "FAILED", j.theme.Danger
				}
				if r.State == loopStopped {
					label, color = "STOPPED", j.theme.Faint
				}
			}
			content = append(content, j.badge(label, color))
			meta := fmt.Sprintf("round %d", r.Round)
			if r.Revision > 0 {
				meta += fmt.Sprintf(" · revision %d", r.Revision)
			}
			if sec == tabPlanned {
				meta = r.Batch + " · not started"
			}
			if sec == tabNeedsYou || sec == tabInProgress || sec == tabInReview {
				content = append(content, tabStateLine(gateStyle{j.theme}, r, max(1, cw-4)))
			} else {
				content = append(content, j.muted(meta))
			}
			last := r.Repo
			if r.PR > 0 {
				last = fmt.Sprintf("PR #%d", r.PR)
				if r.PRState != "" {
					last += " · " + strings.ToUpper(r.PRState)
				}
				if r.CI != "" {
					last += " · CI " + r.CI
				}
			}
			content = append(content, j.muted(termSafe(last)))
			border := j.theme.Rule
			if i == m.sel && m.col == sec {
				border = j.theme.Focus
			}
			lines = append(lines, strings.Split(j.panelBorder("", content, cw, 9, border), "\n")...)
			if n+1 < end-start {
				lines = append(lines, "")
			}
		}
		if len(in) == 0 {
			lines = append(lines, strings.Split(j.panel("", []string{j.muted("Nothing here.")}, cw, 5), "\n")...)
		}
		if end < len(in) {
			lines = append(lines, j.muted(fmt.Sprintf("+%d more · ↓", len(in)-end)))
		} else if start > 0 {
			lines = append(lines, j.muted(fmt.Sprintf("+%d above · ↑", start)))
		}
		columns = append(columns, strings.Join(lines, "\n"))
	}
	body = append(body, strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, interleaveColumns(columns)...), "\n")...)
	footer := "←→ columns · ↑↓ loops · enter open · e edit · tab contractors · r repo · s stop · d delete · , settings · esc back"
	if m.deleteNote != "" {
		footer = m.deleteNote
	}
	v := j.screenView(header, body, jobsWrap([]string{footer}, w))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.BackgroundColor = lipgloss.Color(j.theme.Ground)
	return v
}
