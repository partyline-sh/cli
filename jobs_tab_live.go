package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/jobs"
)

const jobsRunsPageSize = 12

func (m *jobsTabModel) openRun(r jobs.Run, back int) {
	m.runID, m.jobID = r.ID, r.JobID
	m.screen, m.backScreen = 2, back
	m.run = r
	m.live = !r.State.Terminal()
	m.follow = true
	m.raw = false
	m.scroll = 0
	m.activityScroll = 0
	m.log = ""
	m.activity = nil
	m.summary = nil
	m.notice = ""
	m.worktree = ""
	m.deadline = time.Time{}
}

// Always seek to a bounded tail, including on the first read.
func jobsReadTail(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) || path == "" {
		return "No output yet.", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	cut := info.Size() > limit
	if cut {
		if _, err = f.Seek(-limit, io.SeekEnd); err != nil {
			return "", err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if cut {
		if i := strings.IndexByte(string(b), '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return string(b), err
}
func (m jobsTabModel) liveJob() (jobs.Definition, bool) {
	for _, r := range m.rows {
		if r.Def.ID() == m.jobID {
			return r.Def, true
		}
	}
	return jobs.Definition{}, false
}
func (m jobsTabModel) runEnd() time.Time {
	if !m.run.Ended.IsZero() {
		return m.run.Ended
	}
	return m.overviewNow()
}

// jobsPhaseNames is the supervisor's phase order: state is promoted before delivery.
var jobsPhaseNames = []string{"worktree", "engine", "validate", "memory", "deliver"}

func (m jobsTabModel) phaseBoxes(width int) []string { return m.designedPhases(width) }
func (m jobsTabModel) runFacts() []string {
	d, known := m.liveJob()
	out := []string{"THIS RUN CAN"}
	if !known || (m.run.DefinitionHash != "" && d.Hash() != m.run.DefinitionHash) {
		out = append(out, "Run definition unavailable.")
	} else {
		full := d.Has(jobs.CapFull)
		for _, c := range []struct {
			cap  jobs.Capability
			text string
		}{{jobs.CapReadRepo, "read its repository"}, {jobs.CapWriteWorktree, "write its worktree"}, {jobs.CapNetwork, "use the network"}, {jobs.CapWebSearch, "search the web"}} {
			word := "cannot "
			if full || d.Has(c.cap) || c.cap == jobs.CapReadRepo {
				word = "can "
			}
			out = append(out, word+c.text)
		}
		if full {
			out = append(out, "can access files outside the worktree")
		} else {
			out = append(out, "cannot write outside run paths")
		}
		if d.Job.Engine == "codex" && !full {
			out = append(out, "can read the Codex login it runs on")
		}
	}
	out = append(out, "", "SO FAR")
	if s := m.summary; s != nil {
		out = append(out, fmt.Sprintf("searches %d · web opens %d", s.Searches, s.PagesOpened), fmt.Sprintf("commands %d · messages %d", s.Commands, s.Messages))
		if s.Tokens != nil {
			out = append(out, fmt.Sprintf("tokens in %d · out %d", s.Tokens.AllInput(), s.Tokens.Output))
		} else {
			out = append(out, "tokens in       out")
		}
	} else {
		out = append(out, "searches     web opens", "commands     messages", "tokens in       out")
	}
	// The run record is its own launch snapshot: Notify is set at Start when the
	// definition had a destination, so a later edit of the job cannot change it.
	if m.run.State.Terminal() {
		out = append(out, "", "DELIVERY")
		if m.run.Notify == nil {
			out = append(out, "no delivery")
		} else if m.run.Notify.Reason != "" {
			out = append(out, jobsPlain(m.run.Notify.Status+" · "+m.run.Notify.Reason))
		} else {
			out = append(out, jobsPlain(m.run.Notify.Status))
		}
		return out
	}
	out = append(out, "", "WHEN IT ENDS")
	if m.run.Notify == nil {
		out = append(out, "no delivery")
	} else {
		// Slack is the only destination a definition may name (jobs.Job validation).
		out = append(out, "Deliver result to slack")
	}
	return out
}

// runBudget is the run's own time limit from its launch snapshot.
func (m jobsTabModel) runBudget() string { return jobsBudgetLabel(m.run.Started, m.deadline) }

// jobsRunBudget is a run's own time limit: its launch deadline less its start. It is
// never the job's current definition, which may have been edited since the launch.
func jobsRunBudget(started, deadline time.Time) (time.Duration, bool) {
	if deadline.IsZero() || started.IsZero() || !deadline.After(started) {
		return 0, false
	}
	return deadline.Sub(started), true
}
func jobsBudgetLabel(started, deadline time.Time) string {
	budget, ok := jobsRunBudget(started, deadline)
	if !ok {
		return " / unavailable"
	}
	if budget%time.Minute == 0 {
		return fmt.Sprintf(" / %dm", int(budget/time.Minute))
	}
	return " / " + jobsElapsed(budget)
}

// jobsLaunchDeadline reads only the deadline from a run directory's launch.json.
func jobsLaunchDeadline(dir string) time.Time {
	var launch struct{ Deadline time.Time }
	if b, err := jobsReadTail(filepath.Join(dir, "launch.json"), 1024*1024); err == nil {
		_ = json.Unmarshal([]byte(b), &launch)
	}
	return launch.Deadline
}
func (m jobsTabModel) activityRoom() int {
	if m.w < 120 {
		return 3
	}
	return max(1, m.h-19)
}
func (m jobsTabModel) activityWidth() int {
	if m.w >= 120 {
		return max(1, m.w-4-max(34, (m.w-4)/3)-6)
	}
	return max(1, m.w-4)
}
func (m jobsTabModel) activityLines(width int) []string {
	state := "following"
	if !m.follow {
		state = "follow paused"
	}
	title := "ACTIVITY · " + state
	var out []string
	if m.raw {
		title = "RAW LOG · tail · " + state
		out = jobsTabLines(m.log, width)
	} else {
		for _, a := range m.activity {
			color := m.theme.Muted
			switch a.Kind {
			case "search":
				color = m.theme.Focus
			case "open":
				color = m.theme.Success
			case "find":
				color = m.theme.Attention
			case "command":
				color = m.theme.Codex
			case "message":
				color = m.theme.Claude
			case "turn":
				color = m.theme.Gemini
			}
			kind := lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render(jobsPlain(a.Kind))
			out = append(out, ansix.Truncate(a.At.Format("15:04:05")+" "+kind+" "+jobsPlain(a.Text), width, "…"))
		}
	}
	if len(out) == 0 {
		out = []string{"No engine events yet."}
	}
	room := m.activityRoom()
	off := min(m.activityScroll, max(0, len(out)-room))
	if m.follow {
		off = max(0, len(out)-room)
	}
	return append([]string{title}, out[off:min(len(out), off+room)]...)
}
func (m jobsTabModel) liveView() tea.View { return m.designedLiveView() }
func (m jobsTabModel) runsView() tea.View { return m.designedRunsView() }
