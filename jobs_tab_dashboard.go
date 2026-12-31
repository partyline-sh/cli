package main

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

// The Jobs overview, without frames: what needs you first, with the key that handles each item,
// then the jobs and today's runs; beside them the selected job. The facts are the ones the list
// and the job's own screens hold (jobsAttention, todayLines); this file only lays them out.

// jobsOverviewWide is the width from which the selected job sits beside the list, not under it.
const jobsOverviewWide = 100

// jobsNeedsShown is how many NEEDS YOU items are listed before "+ n more".
const jobsNeedsShown = 5

// overviewNeeds is the NEEDS YOU list: each item's job, what is wrong, and the key that handles
// it. Empty when nothing needs the person.
func (m jobsTabModel) overviewNeeds(width int) []string {
	var items []string
	for _, row := range m.rows {
		items = append(items, jobsAttention(row)...)
	}
	if len(items) == 0 {
		return nil
	}
	nameW := min(max(10, width/5), 16)
	out := []string{m.ink(fmt.Sprintf("NEEDS YOU  %d", len(items)), m.theme.Warning)}
	for i, item := range items {
		if i == jobsNeedsShown && len(items) > jobsNeedsShown+1 {
			out = append(out, m.muted(fmt.Sprintf("  + %d more", len(items)-i)))
			break
		}
		// "job · what is wrong · key action (run id)"; a broken jobs.yaml has no job to name.
		if at := strings.LastIndex(item, " ("); at >= 0 && strings.HasSuffix(item, ")") {
			item = item[:at]
		}
		parts := strings.Split(item, " · ")
		line := m.ink("▲ ", m.theme.Warning)
		if len(parts) < 3 {
			out = append(out, ansix.Truncate(line+m.muted(item), width, "…"))
			continue
		}
		keys := strings.NewReplacer("enter ", "⏎ ", "a review and approve", "a approve").Replace(strings.Join(parts[2:], " · "))
		what := jobsPad(m.muted(parts[1]), max(1, width-2-nameW-ansix.StringWidth(keys)-1))
		out = append(out, ansix.Truncate(line+jobsPad(m.ink(parts[0], m.theme.Text), nameW)+what+" "+m.ink(keys, m.theme.Faint), width, "…"))
	}
	return out
}

// overviewJobs is the list: a mark for the job's state, its name, when it runs and what is next.
// room rows hold the heading and the window of jobs around the selected one.
func (m jobsTabModel) overviewJobs(width, room int) []string {
	nameW, whenW := min(max(10, width/4), 22), min(max(10, width/4), 16)
	out := []string{jobsPad(m.strong("JOBS"), nameW+4) + m.ink(jobsPad("when", whenW)+"next", m.theme.Faint)}
	if len(m.rows) == 0 {
		return append(out, m.muted("No jobs registered. Use n to create one."))
	}
	names := map[string]int{}
	for _, r := range m.rows {
		names[r.Def.Job.Name]++
	}
	visible := max(1, room-1)
	start := min(max(0, m.sel-visible+1), max(0, len(m.rows)-visible))
	for i := start; i < len(m.rows) && i < start+visible; i++ {
		r := m.rows[i]
		now := m.overviewNow()
		mark, color, next := " ", m.theme.Muted, "on event"
		if !r.Next.IsZero() {
			next = "in " + tabAge(r.Next.Sub(now))
		}
		if r.Paused {
			mark, next = "‖", "paused"
		}
		if len(jobsAttention(r)) > 0 {
			mark, color = "▲", m.theme.Warning
		}
		if jobsLockedTerminal(r) != nil {
			next = "blocked"
		}
		if r.Active != nil && !r.Active.State.Terminal() {
			mark, color, next = "●", m.theme.Success, "running "+tabAge(now.Sub(r.Active.Started))
		}
		name := jobsPlain(r.Def.Job.Name)
		if len(r.Problems) > 0 {
			name = jobsPlain(filepath.Base(r.Repo))
		} else if names[r.Def.Job.Name] > 1 {
			name += " · " + jobsPlain(filepath.Base(r.Repo)) // two repositories with a job of this name
		}
		bar, label := "  ", m.muted(name)
		if i == m.sel {
			bar, label = m.ink("▌ ", m.theme.Focus), m.strong(name)
		}
		out = append(out, ansix.Truncate(bar+m.ink(mark, color)+" "+jobsPad(label, nameW)+jobsPad(m.muted(jobsWhen(r.Def.Job)), whenW)+m.ink(next, color), width, "…"))
	}
	return out
}

// overviewToday is today's runs: when, which job, how it went.
func (m jobsTabModel) overviewToday(width int) []string {
	out := []string{m.strong("TODAY")}
	for _, line := range m.todayLines()[1:] {
		at, rest, ok := strings.Cut(line, " ")
		name, outcome, named := strings.Cut(rest, " · ")
		if !ok || !named {
			out = append(out, m.muted(line)) // "No runs today."
			continue
		}
		first, more, _ := strings.Cut(outcome, " · ")
		color := m.theme.Muted
		switch {
		case first == "missed" || strings.Contains(first, "fail") || strings.Contains(first, "timed out"):
			color = m.theme.Warning
		case first == "running" || first == "succeeded":
			color = m.theme.Success
		}
		text := m.ink(first, color)
		if more != "" {
			text += m.ink(" · "+more, m.theme.Faint)
		}
		out = append(out, ansix.Truncate(m.ink(at+"  ", m.theme.Faint)+jobsPad(m.muted(name), min(max(10, width/5), 16))+text, width, "…"))
	}
	return out
}

// jobsFacts is what a job runs as, in one line: engine and model, its posture, what it may
// reach, where it reports, and its time limit.
func (m jobsTabModel) jobsFacts(r jobRow) string {
	j := r.Def.Job
	facts := []string{jobsPlain(j.Engine)}
	if j.Model != "" {
		facts[0] += " " + jobsPlain(j.Model)
	}
	posture := m.muted("sandboxed")
	if r.Def.Has(jobs.CapFull) {
		posture = m.ink("full access", m.theme.Warning) // not a detail: it can write anywhere
	}
	if r.Def.Has(jobs.CapNetwork) {
		facts = append(facts, "network")
	}
	if r.Def.Has(jobs.CapWebSearch) {
		facts = append(facts, "web search")
	}
	if len(j.Notify) > 0 {
		facts = append(facts, "→ "+jobsPlain(strings.Join(j.Notify, ", ")))
	}
	if j.State {
		facts = append(facts, "memory on")
	}
	limit := j.Limit.Minutes
	if limit <= 0 {
		limit = jobs.DefaultMinutes
	}
	facts = append(facts, fmt.Sprintf("%dm limit", limit))
	sep := m.muted(" · ")
	return m.muted(facts[0]) + sep + posture + sep + m.muted(strings.Join(facts[1:], " · "))
}

// overviewRunning is the selected job's live run: the time it has used of its budget, the step
// it is on, and the last thing it did.
func (m jobsTabModel) overviewRunning(r jobRow, width int) []string {
	run, now := r.Active, m.overviewNow()
	elapsed := now.Sub(run.Started)
	if elapsed < 0 {
		elapsed = 0
	}
	// The run's own budget, as on the live screen; an empty bar when it is unknown.
	const cells = 20
	used := 0
	if budget, ok := jobsRunBudget(run.Started, r.Deadline); ok {
		used = min(cells, int(elapsed/(budget/cells)))
	}
	label := func(s string) string { return m.ink(jobsPad(s, 11), m.theme.Faint) }
	out := []string{label("time used") + m.ink(strings.Repeat("━", used), m.theme.Success) + m.ink(strings.Repeat("━", cells-used), m.theme.Faint) +
		m.muted("  "+jobsElapsed(elapsed)+strings.Replace(jobsBudgetLabel(run.Started, r.Deadline), " / ", " of ", 1))}
	var steps []string
	for _, name := range jobsPhaseNames {
		step := m.ink(name, m.theme.Faint)
		for _, phase := range run.Phases {
			switch {
			case phase.Name != name || phase.Note == "skipped":
			case !phase.EndedAt.IsZero():
				step = m.ink("✓ "+name, m.theme.Success)
			default:
				step = m.ink("● "+name, m.theme.Text)
			}
		}
		steps = append(steps, step)
	}
	out = append(out, label("steps")+strings.Join(steps, "  "))
	if n := len(r.Activity); n > 0 {
		last := r.Activity[n-1]
		out = append(out, label("latest")+m.muted(jobsPlain(last.Text)+fmt.Sprintf(" · %ds ago", max(0, int(now.Sub(last.At).Seconds())))))
	}
	for i := range out {
		out[i] = ansix.Truncate(out[i], width, "…")
	}
	return out
}

// overviewSchedule is when the selected job runs next, when it last succeeded, and whether this
// machine has approved the definition it would run.
func (m jobsTabModel) overviewSchedule(r jobRow, width int) []string {
	label := func(s string) string { return m.strong(jobsPad(s, 11)) }
	next := m.muted("on event")
	if reason := jobsScheduleBlocked(r); reason != "" {
		next = m.ink(jobsPlain(reason), m.theme.Warning)
	} else if !r.Next.IsZero() {
		var runs []string
		for at, i := r.Next, 0; i < 3 && !at.IsZero(); i++ {
			runs = append(runs, at.In(jobsLocation(r)).Format("Mon 15:04"))
			at = nextJobsRun(r.Def.Job.On.Schedule, r.Def.Coordination.TZ, at)
		}
		next = m.muted(strings.Join(runs, " · "))
	}
	ok := m.muted("never run")
	for _, run := range jobsRowHistory(r) {
		if run.State == jobs.Succeeded {
			ok = m.ink(run.Ended.In(jobsLocation(r)).Format("Mon 15:04"), m.theme.Success) + m.muted(" · "+jobsDetailDuration(run, m.overviewNow()))
			break
		}
	}
	hash := r.ApprovalHash
	if hash == "" && r.Approved {
		hash = r.Def.Hash()
	}
	approval := m.ink("needs approval", m.theme.Warning)
	switch {
	case r.Approved:
		approval = m.muted("approved here")
	case hash != "":
		approval = m.ink("changed since approval", m.theme.Warning)
	}
	if hash != "" {
		approval += m.muted(" · " + hash[:min(8, len(hash))])
	}
	out := []string{label("NEXT RUNS") + next, label("LAST OK") + ok, label("APPROVAL") + approval}
	for i := range out {
		out[i] = ansix.Truncate(out[i], width, "…")
	}
	return out
}

// overviewJob is the selected job: its name and state, where and when it runs and as what, its
// live run or its last result, then its schedule and approval.
func (m jobsTabModel) overviewJob(width int) []string {
	if len(m.rows) == 0 {
		return []string{m.strong("Schedule repeatable work."), "", m.muted("n new job: a prompt, an engine and a schedule")}
	}
	r := m.rows[m.sel]
	if len(r.Problems) > 0 {
		out := []string{m.strong(jobsPlain(filepath.Base(r.Repo))), m.muted(jobsPlain(r.Repo)), ""}
		for _, line := range jobsWrap([]string{jobsPlain(strings.Join(r.Problems, "; "))}, width) {
			out = append(out, m.ink(line, m.theme.Warning))
		}
		return out
	}
	running := r.Active != nil && !r.Active.State.Terminal()
	status := ""
	switch {
	case running:
		status = m.ink("● running", m.theme.Success)
	case jobsLockedTerminal(r) != nil:
		status = m.ink(jobsBlockedUntilAccepted, m.theme.Warning)
	case r.Paused:
		status = m.muted("‖ paused")
	case !r.Approved:
		status = m.ink("needs approval", m.theme.Warning)
	}
	name := m.strong(ansix.Truncate(jobsPlain(r.Def.Job.Name), max(1, width-ansix.StringWidth(status)-2), "…"))
	if status != "" {
		name += strings.Repeat(" ", max(2, width-ansix.StringWidth(name)-ansix.StringWidth(status))) + status
	}
	out := []string{name,
		ansix.Truncate(m.muted(jobsPlain(filepath.Base(r.Repo))+" · "+jobsWhen(r.Def.Job)+" · "+jobsPlain(r.Def.Coordination.TZ)), width, "…"),
		ansix.Truncate(m.jobsFacts(r), width, "…")}
	if r.Def.Job.Description != "" {
		out = append(out, jobsWrap([]string{m.muted(jobsPlain(r.Def.Job.Description))}, width)...)
	}
	out = append(out, "")
	keys := "⏎ history, briefing & memory   r run now"
	if running {
		out = append(out, m.overviewRunning(r, width)...)
		keys = "⏎ live view   s stop"
	} else {
		out = append(out, m.overviewLastResult(r, width)...)
	}
	if out[len(out)-1] != "" {
		out = append(out, "")
	}
	out = append(out, m.overviewSchedule(r, width)...)
	return append(out, "", m.ink(keys, m.theme.Faint))
}

func (m jobsTabModel) dashboardView() tea.View {
	width := max(1, m.w-4)
	header := m.overviewHeader()
	room := max(1, m.h-len(header)-7)
	var body []string
	if width >= jobsOverviewWide {
		leftW := (width - 2) / 2
		needs, today := m.overviewNeeds(leftW-2), m.overviewToday(leftW-2) // clear of the rule between the columns
		left := needs
		if len(needs) > 0 {
			left = append(left, "")
		}
		// TODAY gets a third of the column at most. Uncapped, an hourly job filled the column by
		// evening and left the job list one row. It is in time order, so the newest runs stay.
		if keep := max(4, room/3); len(today) > keep {
			hidden := len(today) - keep
			today = append([]string{today[0], m.muted(fmt.Sprintf("↑ %d earlier", hidden))}, today[len(today)-keep+2:]...)
		}
		// The jobs take what the two lists leave, and never less than the heading and a job.
		left = append(left, m.overviewJobs(leftW-2, max(2, room-len(left)-len(today)-1))...)
		left = append(append(left, ""), today...)
		right := m.overviewJob(width - leftW - 2)
		for i := 0; i < max(len(left), len(right)); i++ {
			l, r := "", ""
			if i < len(left) {
				l = left[i]
			}
			if i < len(right) {
				r = right[i]
			}
			body = append(body, jobsPad(l, leftW)+m.ink("│ ", m.theme.Faint)+r)
		}
		// pgup/pgdown move the page here too; the keys line has always said so.
		body = body[min(m.scroll, max(0, len(body)-room)):]
	} else {
		// Narrow: one column, the selected job under the list; pgup/pgdown scroll all of it.
		if needs := m.overviewNeeds(width); len(needs) > 0 {
			body = append(needs, "")
		}
		body = append(body, m.overviewJobs(width, 7)...)
		body = append(append(body, ""), m.overviewJob(width)...)
		body = append(append(body, ""), m.overviewToday(width)...)
		body = body[min(m.scroll, max(0, len(body)-room)):]
	}
	if m.err != nil {
		body = append([]string{m.ink("Error: "+jobsPlain(m.err.Error()), m.theme.Danger)}, body...)
	}
	if m.notice != "" {
		body = append([]string{jobsPlain(m.notice)}, body...)
	}
	return m.screenView(header, body, []string{"↑↓ move · ⏎ open · r run · p pause · e edit · n new · s stop · a approve", "A accept · N resend · x delete · pgup/pgdown scroll · 1 2 3 tabs · " + jobsPhoneHint})
}
