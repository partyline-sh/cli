package main

import (
	"context"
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
	uitheme "partyline.sh/partyline/internal/theme"
)

// All persistence and runner reads run in commands, never Update or View.
type jobsTabModel struct {
	theme                       uitheme.Theme
	act                         jobsActions
	rows                        []jobRow
	runs                        []jobs.Run
	jobID, runID                string
	sel, runSel, screen, scroll int
	w, h                        int
	generation                  int
	loading                     bool
	err                         error
	run                         jobs.Run
	log                         string
	notice                      string
	form                        jobsTabForm
	modal, diff                 string
	modalScroll                 int
	pending                     bool
	cancelAction                context.CancelFunc
	target                      jobRow
	targetRun                   string
}
type jobsTabLoaded struct {
	generation int
	rows       []jobRow
	runs       []jobs.Run
	run        jobs.Run
	log        string
	err        error
}
type jobsTabTick struct{ generation int }

func newJobsTabModel(a jobsActions) jobsTabModel {
	return jobsTabModel{act: a, theme: tmuxTheme(), w: 80, h: 24, loading: true}
}
func (m jobsTabModel) Init() tea.Cmd { return m.load() }
func (m jobsTabModel) load() tea.Cmd {
	return func() tea.Msg {
		v := jobsTabLoaded{generation: m.generation}
		switch m.screen {
		case 0:
			v.rows, v.err = m.act.Rows()
		case 1:
			v.runs, v.err = m.act.History(m.jobID)
		case 2:
			v.run, v.err = m.act.Runner().Get(m.runID)
			if v.err == nil && v.run.LogPath != "" {
				f, err := os.Open(v.run.LogPath)
				if os.IsNotExist(err) {
					v.log = "No output yet."
				} else if err != nil {
					v.err = err
				} else {
					// Bound memory even when an agent emits an unlimited log. The full path
					// remains visible so older/larger output can be inspected outside the tab.
					const limit = 8 * 1024 * 1024
					b, err := io.ReadAll(io.LimitReader(f, limit+1))
					f.Close()
					v.err = err
					if len(b) > limit {
						b = b[:limit]
						v.log = "\n[Output truncated at 8 MiB; full log at path above.]"
					}
					v.log = string(b) + v.log
				}
			}
		}
		return v
	}
}
func jobsRowID(r jobRow) string {
	return r.Repo + "\x00" + r.Def.ID() + "\x00" + strings.Join(r.Problems, "\x00")
}
func (m jobsTabModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case jobsTabFormOpened:
		if v.generation != m.generation {
			return m, nil
		}
		m.form = v.form
		m.pending = false
		m.err = v.err
		return m, nil
	case jobsTabPreview:
		if v.generation != m.generation {
			return m, nil
		}
		m.pending = false
		m.err = v.err
		m.diff = v.diff
		m.modalScroll = 0
		if v.err == nil && m.modal == "form" {
			m.modal = "review"
		}
		return m, nil
	case jobsTabActionDone:
		if v.generation != m.generation {
			return m, nil
		}
		if m.cancelAction != nil {
			m.cancelAction()
			m.cancelAction = nil
		}
		m.pending = false
		if v.err != nil {
			m.err = v.err
			m.loading = false
			if m.modal == "" {
				m.notice = v.err.Error()
				return m, tea.Tick(2*time.Second, func(time.Time) tea.Msg { return jobsTabTick{m.generation} })
			}
			return m, nil
		}
		return m, m.closeModal()

	case tea.PasteMsg:
		if m.modal == "form" && !m.pending {
			text := strings.ReplaceAll(strings.ReplaceAll(v.Content, "\r", " "), "\n", " ")
			if (!m.form.editing || m.form.field > 1) && len(m.form.values[m.form.field])+len(text) <= 4096 {
				m.form.values[m.form.field] += text
				m.err = nil
			}
			return m, nil
		}
	case tea.WindowSizeMsg:
		m.w, m.h = max(v.Width, 1), max(v.Height, 1)
	case jobsTabLoaded:
		if v.generation != m.generation || m.modal != "" || m.pending {
			return m, nil
		}
		m.loading = false
		m.err = v.err
		if v.err == nil {
			switch m.screen {
			case 0:
				id := ""
				if len(m.rows) > 0 {
					id = jobsRowID(m.rows[m.sel])
				}
				m.rows = v.rows
				m.sel = min(m.sel, max(0, len(m.rows)-1))
				for i, r := range m.rows {
					if jobsRowID(r) == id {
						m.sel = i
						break
					}
				}
			case 1:
				id := ""
				if len(m.runs) > 0 {
					id = m.runs[m.runSel].ID
				}
				m.runs = v.runs
				m.runSel = min(m.runSel, max(0, len(m.runs)-1))
				for i, r := range m.runs {
					if r.ID == id {
						m.runSel = i
						break
					}
				}
			case 2:
				m.run, m.log = v.run, v.log
			}
		}
		return m, tea.Tick(2*time.Second, func(time.Time) tea.Msg { return jobsTabTick{m.generation} })
	case jobsTabTick:
		if v.generation == m.generation && !m.loading && m.modal == "" && !m.pending {
			m.loading = true
			return m, m.load()
		}
	case tea.KeyPressMsg:
		if v.String() == "ctrl+c" || (v.String() == "q" && m.modal != "form") {
			if m.cancelAction != nil {
				m.cancelAction()
			}
			return m, tea.Quit
		}
		if m.pending {
			if v.String() == "esc" {
				if m.cancelAction != nil {
					m.cancelAction()
					m.cancelAction = nil
				}
				return m, m.closeModal()
			}
			return m, nil
		}
		if m.modal != "" {
			cmd := m.formKey(v)
			return m, cmd
		}
		if cmd, handled := m.actionKey(v.String()); handled {
			return m, cmd
		}
		switch v.String() {
		case "esc":
			if m.screen == 0 {
				return m, tea.Quit
			}
			m.screen--
			m.generation++
			m.loading = true
			m.err = nil
			return m, m.load()
		case "enter":
			if m.screen == 0 && len(m.rows) > 0 && len(m.rows[m.sel].Problems) == 0 {
				m.jobID = m.rows[m.sel].Def.ID()
				m.screen = 1
				m.runs = nil
				m.runSel = 0
			} else if m.screen == 1 && len(m.runs) > 0 {
				m.runID = m.runs[m.runSel].ID
				m.screen = 2
				m.run = jobs.Run{}
				m.log = ""
				m.scroll = 0
			} else {
				return m, nil
			}
			m.generation++
			m.loading = true
			m.err = nil
			return m, m.load()
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "pgup":
			if m.screen == 2 {
				m.move(-max(1, m.h-7))
			}
		case "pgdown":
			if m.screen == 2 {
				m.move(max(1, m.h-7))
			}
		}
	}
	if m.screen == 2 {
		m.scroll = min(m.scroll, max(0, len(m.detailLines())-max(1, m.h-7)))
	}
	return m, nil
}
func (m *jobsTabModel) move(n int) {
	switch m.screen {
	case 0:
		m.sel = max(0, min(m.sel+n, len(m.rows)-1))
	case 1:
		m.runSel = max(0, min(m.runSel+n, len(m.runs)-1))
	case 2:
		m.scroll = max(0, min(m.scroll+n, max(0, len(m.detailLines())-max(1, m.h-7))))
	}
}

// Preserve log newlines; every other control, including ANSI/OSC and bidi, is
// escaped by the shared Jobs terminal sanitizer before wrapping or styling.
func jobsTabLines(s string, w int) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		out = append(out, strings.Split(ansix.Hardwrap(jobsText(line), max(1, w), true), "\n")...)
	}
	return out
}
func (m jobsTabModel) detailLines() []string {
	r := m.run
	text := fmt.Sprintf("Run: %s\nState: %s\nStarted: %s\nEnded: %s\nSlot: %s\nSummary: ", jobsText(r.ID), jobsText(r.Label()), jobsTime(r.Started), jobsTime(r.Ended), jobsText(r.Slot))
	if r.Result != nil {
		text += jobsText(r.Result.Summary) + "\nArtifacts: " + jobsText(strings.Join(r.Result.Artifacts, ", "))
	} else {
		text += "-\nArtifacts: -"
	}
	text += "\nDelivery: " + jobsText(r.DeliveryLabel())
	if r.Notify != nil {
		text += "\nDelivery reason: " + jobsText(r.Notify.Reason)
		for i, p := range r.Notify.Parts {
			text += fmt.Sprintf("\nPart %d: %s HTTP %d %s", i+1, jobsText(p.Status), p.Code, jobsText(p.Reason))
		}
	}
	text += "\nReason: " + jobsText(r.Reason) + "\nKnown remaining processes:"
	if len(r.Leftover) == 0 {
		text += " none recorded"
	}
	for _, p := range r.Leftover {
		text += fmt.Sprintf("\n  PID %d %s (started %s)", p.PID, jobsText(p.Command), jobsText(p.StartTime))
	}
	text += "\nOutput log: " + jobsText(r.LogPath) + "\n"
	// Metadata is already sanitized, whereas the log keeps its line breaks.
	out := strings.Split(ansix.Hardwrap(text, max(1, m.w-4), true), "\n")
	return append(out, jobsTabLines(m.log, m.w-4)...)
}
func (m jobsTabModel) View() tea.View {
	if m.modal != "" {
		return m.modalView()
	}
	st := gateStyle{m.theme}
	title := "Jobs"
	if m.screen == 1 {
		title += " / run history / " + jobsText(m.jobID)
	}
	if m.screen == 2 {
		title += " / " + jobsText(m.runID)
	}
	lines := strings.Split(st.heading(ansix.Truncate(title, max(1, m.w-4), "…"), max(1, m.w-4)), "\n")
	lines = append(lines, ansix.Truncate(jobsText(m.notice), max(1, m.w-4), "…"))
	room := max(0, m.h-7)
	var body []string
	sel := m.sel * 3
	rowHeight := 3
	switch m.screen {
	case 0:
		for _, r := range m.rows {
			approval, pause, last := "needs approval", "enabled", "never run"
			if r.Approved {
				approval = "approved"
			}
			if r.Paused {
				pause = "paused"
			}
			if r.Last != nil {
				last = r.Last.Label() + " · notify " + r.Last.DeliveryLabel()
			}
			body = append(body, jobsText(r.Def.Job.Name+" · "+r.Repo),
				jobsText("next "+jobsTime(r.Next)+" · "+r.Trigger),
				jobsText(approval+" · "+pause+" · last "+last))
			if len(r.Problems) > 0 {
				body[len(body)-3] = jobsText(r.Repo)
				body[len(body)-2] = jobsText(strings.Join(r.Problems, "; "))
				body[len(body)-1] = "Invalid job definition"
			}
		}
		if len(body) == 0 {
			body = []string{"No jobs registered."}
		}
	case 1:
		rowHeight = 2
		sel = m.runSel * rowHeight
		for _, r := range m.runs {
			body = append(body, jobsText(r.Label()+" · "+r.ID+" · notify "+r.DeliveryLabel()), jobsText(jobsTime(r.Started)+" · "+r.Slot))
		}
		if len(body) == 0 {
			body = []string{"No runs yet."}
		}
	case 2:
		body = m.detailLines()
		sel = m.scroll
	}
	if m.err != nil && m.notice == "" {
		body = []string{"Error: " + jobsText(m.err.Error())}
		sel = 0
	} else if m.loading && ((m.screen == 0 && len(m.rows) == 0) || (m.screen == 1 && len(m.runs) == 0) || (m.screen == 2 && m.run.ID == "")) {
		body = []string{"Loading…"}
		sel = 0
	}
	off := 0
	if room > 0 {
		page := max(1, room/rowHeight) * rowHeight
		off = sel / page * page
	}
	if m.screen == 2 {
		off = min(sel, max(0, len(body)-room))
	}
	for i := off; i < len(body) && i < off+room; i++ {
		line := body[i]
		if m.screen != 2 {
			if i >= sel && i < sel+rowHeight {
				line = "> " + line
			} else {
				line = "  " + line
			}
		}
		lines = append(lines, ansix.Truncate(line, max(1, m.w-4), "…"))
	}
	for len(lines) < m.h-4 {
		lines = append(lines, "")
	}
	hints := []string{"n new · e edit · a approve · r run · p pause · s stop", "A accept · D delete · enter open · esc back · q close"}
	if m.screen == 1 {
		hints[0] = "a approve · r run · p pause · s stop"
	}
	if m.screen == 2 {
		hints = []string{"↑↓/jk scroll · pgup/pgdown page · s stop · A accept", "esc back · q close"}
	}
	if m.pending {
		hints[0] = "Working…"
	}
	for _, hint := range hints {
		lines = append(lines, ansix.Truncate(st.key("", hint), max(1, m.w-4), "…"))
	}
	return m.frame(lines)
}
func (m jobsTabModel) frame(lines []string) tea.View {
	st := gateStyle{m.theme}
	// Use the same themed popup padding as the other tabs, then bound even tiny
	// terminals where there is no room for the normal frame.
	frame := lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
	bounded := strings.Split(frame, "\n")
	if len(bounded) > m.h {
		bounded = bounded[:m.h]
	}
	for i := range bounded {
		bounded[i] = ansix.Truncate(bounded[i], m.w, "")
	}
	v := tea.NewView(strings.Join(bounded, "\n"))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	return v
}
func jobsTabMain() {
	home, err := os.UserHomeDir()
	if err == nil {
		_, err = tea.NewProgram(newJobsTabModel(newJobsActions(home, jobs.Store{Root: filepath.Join(home, ".partyline", "jobs", "runs")}, nil))).Run()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, jobsText(err.Error()))
	}
}
