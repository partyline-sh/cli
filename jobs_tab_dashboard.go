package main

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"partyline.sh/partyline/internal/jobs"
)

func (m jobsTabModel) overviewTable(width, room int) []string {
	inner := max(1, width-4)
	nameW, whenW, nextW := max(10, inner/4), max(10, inner/5), max(12, inner/4)
	historyW := max(1, inner-nameW-whenW-nextW)
	header := jobsPad("JOB", nameW) + jobsPad("WHEN", whenW) + jobsPad("NEXT", nextW) + jobsPad("LAST RUNS", historyW)
	out := []string{m.muted("  " + header), ""}
	if len(m.rows) == 0 {
		return append(out, m.muted("  No jobs registered. Use n to create one."))
	}
	// A selected row stays visible independently of the detail card.
	start := 0
	if m.sel*3 >= max(3, room-2) {
		start = max(0, m.sel-(max(1, (room-6)/3)-1))
		if m.w < 120 {
			start = m.sel
		}
	}
	for i := start; i < len(m.rows); i++ {
		r := m.rows[i]
		mark, color, next := "○", m.theme.Muted, "on event"
		if !r.Next.IsZero() {
			next = jobsUntil(r.Next, m.overviewNow())
		}
		if r.Paused {
			mark, next = "‖", "paused"
		}
		if len(jobsAttention(r)) > 0 {
			mark, color = "▲", m.theme.Attention
		}
		if jobsLockedTerminal(r) != nil {
			next = "blocked"
		}
		if r.Active != nil && !r.Active.State.Terminal() {
			mark, color, next = "●", m.theme.Success, "running "+jobsElapsed(m.overviewNow().Sub(r.Active.Started))
		}
		name := m.ink(mark, color) + " " + m.strong(jobsPlain(r.Def.Job.Name))
		row := jobsPad(name, nameW) + jobsPad(jobsWhen(r.Def.Job), whenW) + jobsPad(m.ink(next, color), nextW) + jobsPad(m.runBlocks(r), historyW)
		prefix := "  "
		if i == m.sel {
			prefix = m.ink("▎ ", m.theme.Focus)
		}
		if i == m.sel && m.w >= 120 {
			selected := m.panelBorder("", []string{row, m.muted("  " + jobsPlain(filepath.Base(r.Repo)))}, width, 0, m.theme.Focus)
			out = append(out, strings.Split(selected, "\n")...)
		} else {
			out = append(out, prefix+row, prefix+m.muted("  "+jobsPlain(filepath.Base(r.Repo))), "")
		}
		if m.w < 120 && start == m.sel && i == m.sel && m.sel > 0 {
			break
		}
	}
	return out
}

func (m jobsTabModel) jobBadges(r jobRow, width int) []string {
	j := r.Def.Job
	model := j.Model
	if model == "" {
		model = "default model"
	}
	engineColor := m.theme.Codex
	if j.Engine == "claude" {
		engineColor = m.theme.Claude
	} else if j.Engine == "gemini" {
		engineColor = m.theme.Gemini
	}
	badges := []string{m.badge(jobsPlain(j.Engine)+" · "+jobsPlain(model), engineColor)}
	posture := "sandboxed"
	if r.Def.Has(jobs.CapFull) {
		posture = "full access"
	}
	badges = append(badges, m.badge(posture, m.theme.Success))
	var caps []string
	if r.Def.Has(jobs.CapNetwork) {
		caps = append(caps, "network")
	}
	if r.Def.Has(jobs.CapWebSearch) {
		caps = append(caps, "web search")
	}
	if len(caps) > 0 {
		badges = append(badges, m.badge(strings.Join(caps, " + "), m.theme.Gemini))
	}
	if len(j.Notify) > 0 {
		badges = append(badges, m.badge("→ "+jobsPlain(strings.Join(j.Notify, ", ")), m.theme.Gemini))
	}
	if j.State {
		badges = append(badges, m.badge("memory on", m.theme.Gemini))
	}
	limit := j.Limit.Minutes
	if limit <= 0 {
		limit = jobs.DefaultMinutes
	}
	badges = append(badges, m.badge(fmt.Sprintf("%dm limit", limit), m.theme.Muted))
	return jobsBadgeRows(badges, width)
}

func (m jobsTabModel) overviewCard(width, height int) string {
	if len(m.rows) == 0 {
		return m.panel("GET STARTED", []string{"Schedule repeatable work.", "", m.muted("n new job · configure a prompt, engine and schedule")}, width, height)
	}
	r := m.rows[m.sel]
	inner := max(1, width-4)
	lines := []string{m.strong(jobsPlain(r.Def.Job.Name)) + "  " + m.muted(jobsPlain(filepath.Base(r.Repo))+" · "+jobsWhen(r.Def.Job)+" · "+jobsPlain(r.Def.Coordination.TZ)), ""}
	if r.Def.Job.Description != "" {
		lines = append(lines, jobsWrap([]string{jobsPlain(r.Def.Job.Description)}, inner)...)
		lines = append(lines, "")
	}
	lines = append(lines, m.jobBadges(r, inner)...)
	lines = append(lines, "")
	// The existing facts retain launch-snapshot budgets, approval evidence and
	// blocked-run semantics; presentation adds groups without inventing telemetry.
	facts := m.overviewDetail()
	for i, line := range facts {
		if line == "LIVE · "+func() string {
			if r.Active != nil {
				return jobsPlain(r.Active.ID)
			}
			return ""
		}() || line == "NEXT RUNS" {
			facts = facts[i:]
			break
		}
	}

	if r.Active != nil && !r.Active.State.Terminal() {
		var live []string
		for _, line := range facts {
			if strings.HasPrefix(line, "LIVE ·") {
				line = m.ink("● RUNNING", m.theme.Success) + "  " + m.muted(strings.TrimPrefix(line, "LIVE · "))
			} else if strings.Contains(line, " › ") {
				line = m.overviewPhaseChain(*r.Active)
			} else if strings.HasPrefix(line, "time used") {
				line = m.ink(line, m.theme.Success)
			}
			live = append(live, line)
		}
		lines = append(lines, "")
		lines = append(lines, strings.Split(m.panelBorder("", live, inner, 0, m.theme.Success), "\n")...)
	}
	if r.Active == nil || r.Active.State.Terminal() {
		lines = append(lines, m.overviewLastResult(r, inner)...)
	}
	lines = append(lines, "")
	lines = append(lines, m.overviewScheduleRow(r, inner)...)
	lines = append(lines, "", m.muted("enter history, briefing & memory · r run now"))

	return m.panel("", lines, width, height)
}

func (m jobsTabModel) dashboardView() tea.View {
	width := max(1, m.w-4)
	header := m.overviewHeader()
	room := max(1, m.h-len(header)-7)
	wide := m.w >= 120
	leftW := width
	if wide {
		leftW = (width - 2) * 48 / 100
	}
	left := m.overviewTable(leftW, room)
	tableN := len(left)
	attention := []string{}
	for _, row := range m.rows {
		attention = append(attention, jobsAttention(row)...)
	}
	if len(attention) > 0 {
		for i := range attention {
			text := attention[i]
			if at := strings.LastIndex(text, " ("); at >= 0 && strings.HasSuffix(text, ")") {
				text = text[:at]
			}
			attention[i] = m.ink("▲ "+text, m.theme.Attention)
			for _, key := range []string{"N resend", "A accept", "a review", "enter inspect", "enter open"} {
				letter, rest, _ := strings.Cut(key, " ")
				attention[i] = strings.ReplaceAll(attention[i], key, m.ink(letter, m.theme.Focus)+" "+rest)
			}
		}
		left = append(left, strings.Split(m.panel("NEEDS ATTENTION", attention, leftW, 0), "\n")...)
		left = append(left, "")
	}
	today := m.todayLines()
	left = append(left, strings.Split(m.panel("TODAY", today[1:], leftW, 0), "\n")...)
	var body []string
	if wide {
		off := min(m.scroll, max(0, len(left)-room))
		left = left[off:min(len(left), off+room)]
		for i := range left {
			left[i] = jobsPad(left[i], leftW)
		}
		body = jobsColumns(strings.Join(left, "\n"), m.overviewCard(width-leftW-2, room))
	} else {
		// On narrow terminals details stack under the selected job and remain
		// reachable with page scrolling; badges wrap as complete units.
		body = append(append([]string{}, left[:tableN]...), "")
		compact := []string{}
		if len(m.rows) > 0 {
			r := m.rows[m.sel]
			compact = append(compact, m.strong(jobsPlain(r.Def.Job.Name)))
			if r.Def.Job.Description != "" {
				compact = append(compact, jobsPlain(r.Def.Job.Description))
			}
			compact = append(compact, m.jobBadges(r, max(1, width-4))...)
			if r.Active != nil && !r.Active.State.Terminal() {
				compact = append(compact, "RUNNING · time used "+jobsElapsed(m.overviewNow().Sub(r.Active.Started))+jobsBudgetLabel(r.Active.Started, r.Deadline))
			} else if !r.Next.IsZero() {
				compact = append(compact, "Next: "+r.Next.In(jobsLocation(r)).Format("Mon 15:04 MST"))
			}
			if blocked := jobsLockedTerminal(r); blocked != nil {
				compact = append(compact, jobsBlockedUntilAccepted)
			}
		}
		body = append(body, strings.Split(m.panel("", compact, width, 0), "\n")...)

		body = append(body, left[tableN:]...)
		off := min(m.scroll, max(0, len(body)-room))
		body = body[off:min(len(body), off+room)]
	}
	if m.err != nil {
		body = append([]string{m.ink("Error: "+jobsPlain(m.err.Error()), m.theme.Danger)}, body...)
	}
	if m.notice != "" {
		body = append([]string{jobsPlain(m.notice)}, body...)
	}
	return m.screenView(header, body, []string{"enter open · r run · p pause · e edit · n new · s stop · a approve · A accept · N resend · D delete", "↑↓ select · pgup/pgdown scroll · 1/2/3 tabs · esc back · q close"})
}
