package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

const jobsResendWarning = "Re-sending all parts may duplicate messages already delivered to Slack."

// Activity is supervisor telemetry, independent of a job's memory/state format.
// Seek before scanning so even an unexpectedly large telemetry file stays bounded.
func jobsReadActivity(dir string) []jobs.Activity { return jobsReadActivityLimit(dir, 4) }
func jobsReadActivityLimit(dir string, count int) []jobs.Activity {
	f, err := os.Open(filepath.Join(dir, "activity.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	const limit = 64 * 1024
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	cut := info.Size() > limit
	if cut {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return nil
		}
	}
	scanner := bufio.NewScanner(io.LimitReader(f, limit))
	scanner.Buffer(make([]byte, 4096), limit)
	if cut {
		scanner.Scan()
	} // first line may be partial
	var entries []jobs.Activity
	for scanner.Scan() {
		var entry jobs.Activity
		if json.Unmarshal(scanner.Bytes(), &entry) == nil {
			entries = append(entries, entry)
			if len(entries) > count {
				entries = entries[1:]
			}
		}
	}
	return entries
}
func jobsPlain(s string) string { return jobsText(ansix.Strip(s)) }
func jobsRowHistory(r jobRow) []jobs.Run {
	if len(r.History) > 0 {
		return r.History
	}
	if r.Last != nil {
		return []jobs.Run{*r.Last}
	}
	return nil
}
func jobsDeliveryAttention(r jobs.Run) bool {
	switch r.DeliveryLabel() {
	case "uncertain", "partial", "failed":
		return true
	}
	return false
}
func jobsAttention(r jobRow) []string {
	name := jobsPlain(r.Def.Job.Name)
	var out []string
	if len(r.Problems) > 0 {
		out = append(out, jobsPlain(strings.Join(r.Problems, "; ")))
	}
	for _, run := range jobsRowHistory(r) {
		if jobsDeliveryAttention(run) {
			out = append(out, name+" · delivery "+run.DeliveryLabel()+" · N resend ("+jobsPlain(run.ID)+")")
		}
		if strings.Contains(run.Reason, jobsCodexLoginChangedNote) || strings.Contains(run.StateNote, "Codex login changed during the run") {
			out = append(out, name+" · Codex login changed during the run · codex login")
		}
	}
	if !r.Approved && len(r.Problems) == 0 {
		status := "definition needs approval"
		if r.ApprovalHash != "" {
			status = "definition changed since approval"
		}
		out = append(out, name+" · "+status+" · a review and approve")
	}
	if r.Last != nil && (r.Last.State == jobs.Failed || r.Last.State == jobs.TimedOut) {
		out = append(out, name+" · last run failed · enter open")
	}
	// Whatever its age: the lock blocks every later start until it is accepted.
	if jobsLockedTerminal(r) != nil {
		out = append(out, name+" · stop not verified · A accept · enter inspect")
	}
	return out
}
func jobsElapsed(d time.Duration) string {
	s := max(0, int(d.Seconds()))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
func jobsUntil(t, now time.Time) string {
	n := max(0, int(t.Sub(now).Minutes()))
	return fmt.Sprintf("in %dh %dm", n/60, n%60)
}
func jobsLocation(r jobRow) *time.Location {
	loc, err := time.LoadLocation(r.Def.Coordination.TZ)
	if err != nil {
		return time.Local
	}
	return loc
}
func jobsWhen(j jobs.Job) string {
	if j.On.Schedule == "0 * * * *" {
		return "hourly"
	}
	if j.On.Event != "" {
		return "on " + j.On.Event
	}
	f := strings.Fields(j.On.Schedule)
	if len(f) == 5 && f[2] == "*" && f[3] == "*" && f[4] != "*" {
		var day, hour, minute int
		if _, err := fmt.Sscanf(f[4], "%d", &day); err == nil && day >= 0 && day <= 7 && f[4] == fmt.Sprint(day) {
			if _, err = fmt.Sscanf(f[1], "%d", &hour); err == nil {
				if _, err = fmt.Sscanf(f[0], "%d", &minute); err == nil && f[0] == fmt.Sprint(minute) && f[1] == fmt.Sprint(hour) {
					return fmt.Sprintf("%s %02d:%02d", strings.ToLower(time.Weekday(day % 7).String()[:3]), hour, minute)
				}
			}
		}
	}
	return jobsTrigger(j)
}
func (m jobsTabModel) overviewNow() time.Time {
	if !m.now.IsZero() {
		return m.now
	}
	return time.Now()
}
func (m jobsTabModel) overviewHeader() []string {
	now := m.overviewNow()
	running := 0
	var next *jobRow
	for i := range m.rows {
		r := &m.rows[i]
		if r.Active != nil && !r.Active.State.Terminal() {
			running++
		}
		if !r.Paused && !r.Next.IsZero() && jobsLockedTerminal(*r) == nil && (next == nil || r.Next.Before(next.Next)) {
			next = r
		}
	}
	// The Jobs tabs, then where the schedule stands. What needs you is the count on the Jobs tab
	// of the shared header, over this line.
	fields := []string{}
	if running > 0 {
		fields = append(fields, m.ink(fmt.Sprintf("%d running", running), m.theme.Success))
	}
	if next != nil {
		fields = append(fields, m.muted("next: "+jobsPlain(next.Def.Job.Name)+" "+next.Next.In(jobsLocation(*next)).Format("Mon 15:04 MST")+" ("+jobsUntil(next.Next, now)+")"))
	}
	if m.watcher != nil {
		state := "not running"
		if *m.watcher {
			state = "running"
		}
		fields = append(fields, m.muted("watcher "+state))
	}
	status := strings.Join(fields, "   ")
	if compact := m.tabs() + "      " + status; ansix.StringWidth(compact) <= m.w-4 {
		return []string{compact}
	}
	if len(fields) == 0 {
		return []string{m.tabs()}
	}
	return append([]string{m.tabs()}, strings.Split(ansix.Wrap(status, max(1, m.w-4), ""), "\n")...)
}
func jobsSlotTime(r jobs.Run) time.Time {
	if !strings.HasPrefix(r.Slot, "schedule ") {
		return time.Time{}
	}
	s := strings.TrimPrefix(r.Slot, "schedule ")
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
func (m jobsTabModel) todayLines() []string {
	type item struct {
		at   time.Time
		text string
	}
	var items []item
	seen := map[string]bool{}
	now := m.overviewNow()
	// A real start supersedes a missed record for the same slot.
	for _, row := range m.rows {
		for _, r := range jobsRowHistory(row) {
			if r.State != jobs.Missed {
				seen[r.JobID+"\x00"+r.Slot] = true
			}
		}
	}
	for _, row := range m.rows {
		for _, r := range jobsRowHistory(row) {
			slot := jobsSlotTime(r)
			at := r.Started
			if !slot.IsZero() {
				at = slot
			}
			if at.IsZero() || at.In(now.Location()).Format("2006-01-02") != now.Format("2006-01-02") {
				continue
			}
			key := r.JobID + "\x00" + r.Slot
			if r.State == jobs.Missed && seen[key] {
				continue
			}
			outcome := r.Label()
			if r.State == jobs.Missed {
				outcome = "missed"
			} else if !slot.IsZero() && r.Started.After(slot.Add(time.Minute)) {
				// The watcher starts a slot within its first minute; only later is a catch-up.
				outcome += " · caught up " + r.Started.In(now.Location()).Format("15:04")
			}
			items = append(items, item{at: at, text: at.In(now.Location()).Format("15:04") + " " + jobsPlain(row.Def.Job.Name) + " · " + outcome})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	out := []string{"TODAY"}
	for _, i := range items {
		out = append(out, i.text)
	}
	if len(items) == 0 {
		out = append(out, "No runs today.")
	}
	return out
}
func (m jobsTabModel) overviewView() tea.View { return m.dashboardView() }
