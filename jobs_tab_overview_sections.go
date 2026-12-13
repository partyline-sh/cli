package main

import (
	ansix "github.com/charmbracelet/x/ansi"
	"path/filepath"
	"strings"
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
