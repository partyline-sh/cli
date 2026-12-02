package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"partyline.sh/partyline/internal/jobs"
)

func (m jobsTabModel) detailLastRun(width int) string {
	var lines []string
	if len(m.runs) == 0 {
		lines = []string{m.muted("No runs yet. The next scheduled run will appear here.")}
	} else {
		r := m.runs[0]
		color := m.theme.Success
		if r.State != jobs.Succeeded {
			color = m.theme.Attention
		}
		lines = append(lines, m.ink(jobsPlain(r.Label()), color)+m.muted(" · "+m.detailClock(r.Started)+" · "+jobsDetailDuration(r, m.overviewNow())),
			m.muted("Run ID: "+jobsPlain(r.ID)+" · trigger: "+jobsPlain(r.Slot)))
		if r.Result != nil {
			lines = append(lines, "", jobsPlain(r.Result.Summary))
		}
		note := r.StateNote
		if note == "" {
			note = "unchanged"
			if !m.detailRow().Def.Job.State {
				note = "disabled"
			}
		}
		lines = append(lines, "")
		lines = append(lines, jobsBadgeRows([]string{m.badge("delivery: "+r.DeliveryLabel(), m.theme.Gemini), m.badge("memory: "+jobsPlain(note), m.theme.Success)}, max(1, width-4))...)
		if strings.Contains(r.Reason, jobsCodexLoginChangedNote) || strings.Contains(r.StateNote, "Codex login changed during the run") {
			lines = append(lines, m.ink("Codex login changed during the run · codex login", m.theme.Attention))
		}
		if len(m.detail.items) > 0 {
			lines = append(lines, "")
		}
		for _, item := range m.detail.items {
			lines = append(lines, jobsPlain(item))
		}
		lines = append(lines, "", m.footer("b briefing · f feedback · N resend"))
	}
	return m.panel("LAST RUN", lines, width, 0)
}
func (m jobsTabModel) detailHistory(width int) string {
	lines := []string{m.muted("WHEN                 TOOK    RESULT        SLACK")}
	pageSize := max(1, min(6, m.h/5))
	start := m.runSel / pageSize * pageSize
	for i := start; i < len(m.runs) && i < start+pageSize; i++ {
		r := m.runs[i]
		prefix := "  "
		if i == m.runSel {
			prefix = m.ink("› ", m.theme.Focus)
		}
		lines = append(lines, prefix+jobsPad(m.detailClock(r.Started), 21)+jobsPad(jobsDetailDuration(r, m.overviewNow()), 8)+jobsPad(jobsPlain(r.Label()), 14)+jobsPlain(r.DeliveryLabel()))
		if r.Result != nil {
			lines = append(lines, m.muted("  "+jobsPlain(r.Result.Summary)))
		}
	}
	if len(m.runs) == 0 {
		lines = append(lines, "No runs yet.")
	}
	lines = append(lines, "", m.muted("enter open selected run"))
	return m.panel(fmt.Sprintf("HISTORY · Page %d/%d", start/pageSize+1, max(1, (len(m.runs)+pageSize-1)/pageSize)), lines, width, 0)
}
func (m jobsTabModel) detailSetup(width int) string {
	r := m.detailRow()
	j := r.Def.Job
	model := j.Model
	if model == "" {
		model = "default"
	}
	limit := j.Limit.Minutes
	if limit == 0 {
		limit = jobs.DefaultMinutes
	}
	var lines []string
	field := func(key, value string) {
		if strings.TrimSpace(value) == "" {
			value = "—"
		}
		lines = append(lines, m.muted(jobsPad(key, 11))+jobsPlain(value))
	}
	if j.Description != "" {
		field("does", j.Description)
	}
	field("engine", j.Engine+" · "+model)
	field("when", jobsTrigger(j))
	field("timezone", r.Def.Coordination.TZ)
	field("catch-up", j.Catchup)
	field("limit", fmt.Sprintf("%d minutes", limit))
	field("can", strings.Trim(fmt.Sprint(j.Capabilities), "[]"))
	field("prompt", j.Prompt)
	status, color := "needs approval", m.theme.Attention
	if r.Approved {
		status, color = "approved here", m.theme.Success
	}
	lines = append(lines, "", m.ink(status, color), m.muted("e edit · changes require re-approval"))
	return m.panel("SETUP", lines, width, 0)
}
func (m jobsTabModel) detailMemory(width int) string {
	var lines []string
	for _, owner := range []string{"agent/", "human/"} {
		count := 0
		var size int64
		var saved time.Time
		for _, f := range m.detail.files {
			if strings.HasPrefix(f.name, owner) {
				count++
				size += f.size
				if f.saved.After(saved) {
					saved = f.saved
				}
			}
		}
		lines = append(lines, m.strong(owner)+m.muted(fmt.Sprintf(" %d files · %d bytes", count, size)), m.muted("Last saved: "+m.detailClock(saved)))
	}
	lines = append(lines, "", m.footer("m browse memory · f give feedback"), m.muted("the job can read your feedback but never change it"))
	if m.detail.memoryError != "" {
		lines = append(lines, m.ink(jobsPlain(m.detail.memoryError), m.theme.Attention))
	}
	return m.panel("MEMORY", lines, width, 0)
}
func (m jobsTabModel) designedDetailLayout() (tea.View, int) {
	width := max(1, m.w-4)
	row := m.detailRow()
	header := []string{m.ink("☎ jobs", m.theme.Focus) + "  " + m.tabs() + m.muted("   jobs › ") + m.strong(jobsPlain(row.Def.Job.Name))}
	room := max(1, m.h-len(header)-7)
	var body []string
	if m.w >= 120 {
		rightW := max(34, width/3)
		leftW := width - rightW - 2
		left := m.detailLastRun(leftW) + "\n\n" + m.detailHistory(leftW)
		right := m.detailSetup(rightW)
		if row.Def.Job.State {
			right += "\n\n" + m.detailMemory(rightW)
		}
		body = jobsColumns(left, right)
	} else {
		body = strings.Split(m.detailLastRun(width)+"\n\n"+m.detailHistory(width)+"\n\n"+m.detailSetup(width), "\n")
		if row.Def.Job.State {
			body = append(body, strings.Split(m.detailMemory(width), "\n")...)
		}
	}
	limit := max(0, len(body)-room)
	off := min(m.detail.scroll, limit)
	body = body[off:min(len(body), off+room)]
	if m.err != nil {
		body = append([]string{m.ink("Error: "+jobsPlain(m.err.Error()), m.theme.Danger)}, body...)
	}
	if m.notice != "" {
		body = append([]string{jobsPlain(m.notice)}, body...)
	}
	keys := "r run now · p pause · e edit · b briefing · N resend"
	if row.Def.Job.State {
		keys += " · f feedback · m memory"
	}
	return m.screenView(header, body, []string{keys, "↑↓ history · enter run · PgUp/PgDn page · esc back · q close"}), limit
}

func (m jobsTabModel) detailClock(at time.Time) string {
	if at.IsZero() {
		return "—"
	}
	return at.In(jobsLocation(m.detailRow())).Format("Mon 15:04")
}
