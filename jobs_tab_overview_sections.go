package main

import (
	ansix "github.com/charmbracelet/x/ansi"
	"path/filepath"
	"strings"

	"partyline.sh/partyline/internal/jobs"
)

// Called by load, never by View. A briefing is displayed as Markdown headings;
// the dashboard does not interpret a job-specific state schema.
func jobsOverviewBriefing(row jobRow) []string {
	for _, run := range jobsRowHistory(row) {
		if run.Result == nil {
			continue
		}
		for _, path := range run.Result.Artifacts {
			if strings.EqualFold(filepath.Ext(path), ".md") {
				items := jobsDetailHeadings(jobsDetailReadBounded(filepath.Dir(path), filepath.Base(path), jobsDetailFileLimit, "256 KiB"))
				return items[:min(3, len(items))]
			}
		}
	}
	return nil
}

func (m jobsTabModel) overviewScheduleRow(r jobRow, width int) []string {
	cols := [3][]string{{m.muted("NEXT RUNS")}, {m.muted("LAST SUCCESS")}, {m.muted("APPROVAL")}}
	if reason := jobsScheduleBlocked(r); reason != "" {
		cols[0] = append(cols[0], m.ink(jobsPlain(reason), m.theme.Attention))
	} else {
		next := r.Next
		for i := 0; i < 3 && !next.IsZero(); i++ {
			cols[0] = append(cols[0], next.In(jobsLocation(r)).Format("Mon 15:04 MST"))
			next = nextJobsRun(r.Def.Job.On.Schedule, r.Def.Coordination.TZ, next)
		}
		if len(cols[0]) == 1 {
			cols[0] = append(cols[0], m.muted("on event"))
		}
	}
	for _, run := range jobsRowHistory(r) {
		if run.State == jobs.Succeeded {
			cols[1] = append(cols[1], m.ink(run.Ended.In(jobsLocation(r)).Format("Mon 15:04 MST"), m.theme.Success), m.muted(jobsDetailDuration(run, m.overviewNow())))
			break
		}
	}
	if len(cols[1]) == 1 {
		cols[1] = append(cols[1], m.muted("never run"))
	}
	status, color := "needs approval", m.theme.Attention
	if r.Approved {
		status, color = "approved here", m.theme.Success
	}
	cols[2] = append(cols[2], m.ink(status, color))
	hash := r.ApprovalHash
	if hash == "" && r.Approved {
		hash = r.Def.Hash()
	}
	if hash != "" {
		cols[2] = append(cols[2], m.muted(hash[:min(8, len(hash))]))
	}
	colW := max(1, (width-4)/3)
	for i := range cols {
		cols[i] = jobsWrap(cols[i], colW)
		for j := range cols[i] {
			cols[i][j] = jobsPad(cols[i][j], colW)
		}
	}
	out := jobsColumns(strings.Join(cols[0], "\n"), strings.Join(cols[1], "\n"))
	return jobsColumns(strings.Join(out, "\n"), strings.Join(cols[2], "\n"))
}

func (m jobsTabModel) overviewLastResult(r jobRow, width int) []string {
	var lines []string
	for _, run := range jobsRowHistory(r) {
		if run.Result == nil {
			continue
		}
		summary := jobsWrap([]string{jobsPlain(run.Result.Summary)}, width)
		if len(summary) > 3 {
			summary = summary[:3]
			summary[2] = ansix.Truncate(summary[2], max(1, width-1), "") + "…"
		}
		lines = append(lines, m.muted("LAST RESULT"))
		lines = append(lines, summary...)
		for _, heading := range r.Briefing {
			title := jobsPlain(heading)
			if id := jobsDetailItemID(title); id != title && strings.HasPrefix(title, id) {
				title = strings.TrimLeft(strings.TrimPrefix(title, id), " ·:-")
			}
			lines = append(lines, ansix.Truncate(m.muted("› ")+title, width, "…"))
		}
		break
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	history := jobsRowHistory(r)
	if len(history) > 1 {
		lines = append(lines, m.muted("RECENT RUNS"))
		for _, run := range history[:min(3, len(history))] {
			lines = append(lines, m.muted(run.Started.In(jobsLocation(r)).Format("Mon 15:04"))+"  "+jobsPlain(run.Label())+" · "+jobsPlain(run.DeliveryLabel()))
		}
		lines = append(lines, "")
	}
	return lines
}

func (m jobsTabModel) overviewPhaseChain(run jobs.Run) string {
	var parts []string
	for _, name := range jobsPhaseNames {
		label := m.muted(name)
		for _, phase := range run.Phases {
			if phase.Name != name || phase.Note == "skipped" {
				continue
			}
			if !phase.EndedAt.IsZero() {
				label = m.ink("✓ "+name, m.theme.Success)
			} else {
				label = m.ink("● "+name, m.theme.Success)
			}
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, m.muted(" › "))
}
