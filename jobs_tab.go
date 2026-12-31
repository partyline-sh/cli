package main

import (
	"context"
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
	uitheme "partyline.sh/partyline/internal/theme"
)

// All persistence and runner reads run in commands, never Update or View.
type jobsTabModel struct {
	chrome screenChrome
	// winH is the window's height; h is the room the views lay out in (see sized).
	winH int
	// host is the screen drawing with this model's frame when that is not Jobs: Loops' board.
	host                        *screenHost
	detail                      jobsDetail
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
	tab                         int
	scheduleWeek                int
	scheduleDay                 int
	scheduleEntry               int
	schedulePages               []int
	macTZ                       string
	now                         time.Time
	watcher                     *bool
	live, follow, raw, more     bool
	backScreen                  int
	activityScroll              int
	cursors                     []jobs.Run
	activity                    []jobs.Activity
	summary                     *jobs.ActivitySummary
	worktree                    string
	deadline                    time.Time // the live run's own launch deadline; zero when unread
	phone, ascii                bool      // the "jobs" phone switch is on (jobs_tab_phone.go); its mark is drawn as plain text
}
type jobsTabLoaded struct {
	macTZ      string
	generation int
	rows       []jobRow
	runs       []jobs.Run
	run        jobs.Run
	log        string
	err        error
	now        time.Time
	watcher    *bool
	activity   []jobs.Activity
	summary    *jobs.ActivitySummary
	worktree   string
	deadline   time.Time
	more       bool
	detail     jobsDetail
	phone      bool
}
type jobsTabTick struct{ generation int }

func newJobsTabModel(a jobsActions) jobsTabModel {
	return jobsTabModel{act: a, theme: tmuxTheme(), loading: true, ascii: loadMotionPrefs().ASCII}.sized(80, 24)
}
func (m jobsTabModel) Init() tea.Cmd { return tea.Batch(m.load(), m.chrome.load(screenJobs)) }
func (m jobsTabModel) load() tea.Cmd {
	return func() tea.Msg {
		v := jobsTabLoaded{generation: m.generation, now: time.Now(), macTZ: jobsMachineTZ(), phone: screenPhoneOn("jobs")}
		up := watcherAlive()
		v.watcher = &up
		if m.screen == 1 && m.tab == 0 {
			v.rows, v.err = m.act.Rows()
			if v.err != nil {
				return v
			}
		}
		switch m.screen {
		case 3:
			v.rows, v.err = m.act.Rows()
			if v.err == nil {
				v.runs, v.err = m.act.History(m.jobID)
				snapshot := m
				snapshot.rows = v.rows
				v.detail = snapshot.loadJobDetail(v.runs)
			}
		case 0:
			v.rows, v.err = m.act.Rows()
			if v.err == nil && len(v.rows) > 0 {
				i := min(m.sel, len(v.rows)-1)
				v.rows[i].Briefing = jobsOverviewBriefing(v.rows[i])
			}
		case 1:
			if m.tab == 2 {
				var before *jobs.Run
				if len(m.cursors) > 0 {
					before = &m.cursors[len(m.cursors)-1]
				}
				v.runs, v.more, v.err = m.act.RunsPage(before, jobsRunsPageSize)
			} else {
				v.runs, v.err = m.act.History(m.jobID)
			}
		case 2:
			if a, ok := m.act.(*localJobsActions); ok {
				if r, ok := a.runner.(*localJobsRunner); ok && m.jobID != "" && m.live {
					v.run, v.err = r.snapshotForJob(m.jobID, m.runID)
				} else if ok && m.jobID != "" {
					v.run, v.err = r.getForJob(m.jobID, m.runID)
				} else {
					v.run, v.err = a.runner.Get(m.runID)
				}
			} else {
				v.run, v.err = m.act.Runner().Get(m.runID)
			}
			if v.err == nil && m.live {
				dir := filepath.Dir(v.run.LogPath)
				if v.run.LogPath != "" {
					v.activity = jobsReadActivityLimit(dir, 500)
					var summary jobs.ActivitySummary
					if b, err := jobsReadTail(filepath.Join(dir, "activity-summary.json"), 64*1024); err == nil && json.Unmarshal([]byte(b), &summary) == nil {
						v.summary = &summary
					}
					var launch struct {
						Worktree string
						Deadline time.Time
					}
					if b, err := jobsReadTail(filepath.Join(dir, "launch.json"), 1024*1024); err == nil {
						_ = json.Unmarshal([]byte(b), &launch)
						v.worktree, v.deadline = launch.Worktree, launch.Deadline
					}
				}
				if m.raw {
					v.log, v.err = jobsReadTail(v.run.LogPath, 64*1024)
				}
				return v
			}
			if v.err == nil && v.run.LogPath != "" {
				f, err := os.Open(v.run.LogPath)
				if os.IsNotExist(err) {
					v.log = "No output yet."
				} else if err != nil {
					v.err = err
				} else {
					const limit = 8 * 1024 * 1024
					if info, err := f.Stat(); err == nil && info.Size() > limit {
						_, v.err = f.Seek(-limit, io.SeekEnd)
						v.log = "[Showing last 8 MiB; full log at path above.]\n"
					}
					if v.err == nil {
						b, err := io.ReadAll(io.LimitReader(f, limit))
						v.err = err
						v.log += string(b)
					}
					f.Close()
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
	case screenChromeLoaded, screenChromeTick:
		cmd, _ := m.chrome.update(screenJobs, msg)
		return m, cmd
	case jobsDetailRead:
		if v.generation == m.generation {
			m.detail.text = v.text
			m.detail.offset = 0
		}
		return m, nil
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
				return m, tea.Tick(time.Second, func(time.Time) tea.Msg { return jobsTabTick{m.generation} })
			}
			return m, nil
		}
		return m, m.closeModal()

	case tea.PasteMsg:
		if m.screen == 3 && m.detail.mode == "note" && !m.pending {
			text := strings.ReplaceAll(strings.ReplaceAll(v.Content, "\r", " "), "\n", " ")
			if len(m.detail.note)+len(text) <= 4000 {
				m.detail.note += text
			}
			return m, nil
		}
		if m.modal == "form" && !m.pending {
			text := strings.ReplaceAll(strings.ReplaceAll(v.Content, "\r", " "), "\n", " ")
			if (!m.form.editing || m.form.field > 1) && len(m.form.values[m.form.field])+len(text) <= 4096 {
				m.form.values[m.form.field] += text
				m.err = nil
			}
			return m, nil
		}
	case tea.WindowSizeMsg:
		m = m.sized(v.Width, v.Height)
	case jobsPhoneDone:
		m.phone, m.notice = v.on, v.note
		return m, nil
	case jobsTabLoaded:
		m.phone = v.phone // whatever else the load is for: the switch is the machine's, not the view's
		if v.generation != m.generation || m.modal != "" || m.pending || (m.screen == 3 && m.detail.mode != "") {
			return m, nil
		}
		m.loading = false
		m.now, m.watcher = v.now, v.watcher
		m.macTZ = v.macTZ
		m.err = v.err
		if v.err == nil {
			switch m.screen {
			case 3:
				id := ""
				if len(m.runs) > 0 {
					id = m.runs[m.runSel].ID
				}
				if v.rows != nil {
					m.rows = v.rows
					m.sel = min(m.sel, max(0, len(m.rows)-1))
					for i, row := range m.rows {
						if row.Def.ID() == m.jobID {
							m.sel = i
							break
						}
					}
				}
				m.runs, m.detail = v.runs, v.detail
				for i, r := range m.runs {
					if r.ID == id {
						m.runSel = i
						break
					}
				}
				m.runSel = min(m.runSel, max(0, len(m.runs)-1))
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
				if v.rows != nil {
					m.rows = v.rows
					m.sel = min(m.sel, max(0, len(m.rows)-1))
				}
				id := ""
				if len(m.runs) > 0 {
					id = m.runs[m.runSel].JobID + "\x00" + m.runs[m.runSel].ID
				}
				m.runs = v.runs
				m.more = v.more
				m.runSel = min(m.runSel, max(0, len(m.runs)-1))
				for i, r := range m.runs {
					if r.JobID+"\x00"+r.ID == id {
						m.runSel = i
						break
					}
				}
			case 2:
				if v.rows != nil {
					m.rows = v.rows
					m.sel = min(m.sel, max(0, len(m.rows)-1))
				}
				m.run = v.run
				if m.live && !m.follow && !m.raw && len(m.activity) > 0 {
					anchor := m.activity[min(m.activityScroll, len(m.activity)-1)]
					found := false
					for i, a := range v.activity {
						if a == anchor {
							m.activityScroll = i
							found = true
							break
						}
					}
					// Keep the paused frame when its anchor falls outside retention.
					if !found {
						v.activity = m.activity
					}
				}
				if m.live && m.raw && !m.follow && m.log != "" {
					v.log = m.log
				}
				m.log, m.activity = v.log, v.activity
				m.summary, m.worktree, m.deadline = v.summary, v.worktree, v.deadline
			}
		}
		return m, tea.Tick(time.Second, func(time.Time) tea.Msg { return jobsTabTick{m.generation} })
	case jobsTabTick:
		if v.generation == m.generation && !m.loading && m.modal == "" && !m.pending && (m.screen != 3 || m.detail.mode == "") {
			m.loading = true
			return m, m.load()
		}
	case tea.KeyPressMsg:
		if v.String() == "ctrl+c" || (v.String() == "q" && m.modal != "form" && m.detail.mode != "note") {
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
		// Not in a form or a confirmation (above), nor while a feedback note is being typed.
		if m.detail.mode != "note" {
			if quit, taken := m.chrome.switchKey(screenJobs, v.String()); taken {
				if quit {
					if m.cancelAction != nil {
						m.cancelAction()
					}
					return m, tea.Quit
				}
				return m, nil
			}
			if cmd, taken := m.chrome.webKey(v.String()); taken {
				return m, cmd
			}
			if nm, cmd, taken := m.phoneKey(v); taken {
				return nm, cmd
			}
		}
		if m.screen == 3 {
			if cmd, handled := m.jobDetailKey(v); handled {
				return m, cmd
			}
		}
		if v.String() == "1" || v.String() == "2" || v.String() == "3" {
			m.tab = int(v.String()[0] - '1')
			m.screen = 0
			if m.tab == 2 {
				m.screen = 1
				m.runs = nil
				m.runSel = 0
				m.cursors = nil
			}
			m.live = false
			m.scroll = 0
			if m.tab == 1 {
				m.scroll = -1
			}
			m.generation++
			m.loading = true
			return m, m.load()
		}
		if m.tab == 1 && m.screen == 0 {
			return m.scheduleKey(v.String())
		}
		if m.live && m.screen == 2 {
			switch v.String() {
			case "f":
				if m.follow {
					m.activityScroll = max(0, len(m.activity)-m.activityRoom())
					if m.raw {
						m.activityScroll = max(0, len(jobsTabLines(m.log, m.activityWidth()))-m.activityRoom())
					}
				}
				m.follow = !m.follow
				if m.follow {
					m.generation++
					m.loading = true
					return m, m.load()
				}
				return m, nil
			case "l":
				m.raw = !m.raw
				m.log = ""
				m.generation++
				m.scroll = 0
				m.activityScroll = 0
				m.loading = true
				return m, m.load()
			case "w":
				m.notice = "Worktree: " + m.worktree
				return m, nil
			}
		}
		if m.tab == 2 && m.screen == 1 && (v.String() == "pgdown" || v.String() == "pgup" || (v.String() == "down" && m.runSel == len(m.runs)-1) || (v.String() == "up" && m.runSel == 0)) {
			if (v.String() == "pgdown" || v.String() == "down") && m.more && len(m.runs) > 0 {
				last := m.runs[len(m.runs)-1]
				m.cursors = append(m.cursors, jobs.Run{ID: last.ID, JobID: last.JobID, Started: last.Started})
			} else if (v.String() == "pgup" || v.String() == "up") && len(m.cursors) > 0 {
				m.cursors = m.cursors[:len(m.cursors)-1]
			} else {
				return m, nil
			}
			m.runSel = 0
			m.runs = nil
			m.generation++
			m.loading = true
			return m, m.load()
		}
		if cmd, handled := m.actionKey(v.String()); handled {
			return m, cmd
		}
		switch v.String() {
		case "esc":
			if m.screen == 0 {
				return m, tea.Quit
			}
			if m.screen == 2 {
				m.screen = m.backScreen
				m.live = false
			} else {
				m.screen = 0
				m.tab = 0
			}
			m.scroll = 0
			if m.tab == 1 && m.screen == 0 {
				m.scroll = -1
			}
			m.generation++
			m.loading = true
			m.err = nil
			return m, m.load()
		case "enter":
			if m.screen == 0 && len(m.rows) > 0 && len(m.rows[m.sel].Problems) == 0 {
				m.jobID = m.rows[m.sel].Def.ID()
				m.screen = 3
				m.detail = jobsDetail{}
				m.runs = nil
				m.runSel = 0
				if r := m.rows[m.sel].Active; r != nil && !r.State.Terminal() {
					m.openRun(*r, 0)
				}
			} else if m.screen == 1 && len(m.runs) > 0 {
				m.openRun(m.runs[m.runSel], 1)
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
			if m.live && m.screen == 2 && m.w < 120 {
				m.scroll = max(0, m.scroll-m.detailRoom())
				return m, nil
			}
			if m.screen == 0 {
				m.scroll = max(0, m.scroll-m.detailRoom())
			}
			if m.screen == 2 {
				m.move(-m.detailRoom())
			}
		case "pgdown":
			if m.live && m.screen == 2 && m.w < 120 {
				m.scroll += m.detailRoom()
				return m, nil
			}
			if m.screen == 0 {
				m.scroll += m.detailRoom()
			}
			if m.screen == 2 {
				m.move(m.detailRoom())
			}
		}
	}
	if m.screen == 2 && !m.live {
		m.scroll = min(m.scroll, max(0, len(m.detailLines())-m.detailRoom()))
	}
	return m, nil
}
func (m jobsTabModel) detailRoom() int { return max(1, m.h-7-len(m.overviewHeader())) }
func (m *jobsTabModel) move(n int) {
	switch m.screen {
	case 0:
		m.scroll = 0
		m.sel = max(0, min(m.sel+n, len(m.rows)-1))
	case 1:
		m.runSel = max(0, min(m.runSel+n, len(m.runs)-1))
	case 2:
		if m.live {
			if m.follow {
				m.activityScroll = max(0, len(m.activity)-m.activityRoom())
				if m.raw {
					m.activityScroll = max(0, len(jobsTabLines(m.log, m.activityWidth()))-m.activityRoom())
				}
			}
			m.follow = false
			m.activityScroll = max(0, m.activityScroll+n)
			return
		}
		m.scroll = max(0, min(m.scroll+n, max(0, len(m.detailLines())-m.detailRoom())))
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
		text += jobsPlain(r.Result.Summary) + "\nArtifacts: " + jobsText(strings.Join(r.Result.Artifacts, ", "))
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
	if m.screen == 3 {
		return m.jobDetailView()
	}
	if m.screen == 2 && m.live {
		return m.liveView()
	}
	if m.screen == 1 && m.tab == 2 {
		return m.runsView()
	}
	if m.tab == 1 && m.screen == 0 {
		return m.scheduleView()
	}
	if m.screen == 0 {
		return m.overviewView()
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
	lines = append(m.overviewHeader(), lines...)
	lines = append(lines, ansix.Truncate(jobsText(m.notice), max(1, m.w-4), "…"))
	room := max(0, m.h-7-len(m.overviewHeader()))
	var body []string
	sel := m.sel * 3
	rowHeight := 3
	switch m.screen {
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
	hints := []string{"n new · e edit · a approve · r run · p pause · s stop", "A accept · x delete · N resend · enter open · esc back · q close"}
	if m.screen == 1 {
		hints[0] = "a approve · r run · p pause · s stop"
	}
	if m.screen == 2 {
		hints = []string{"↑↓/jk scroll · pgup/pgdown page · s stop · A accept", "N resend · 1/2/3 tabs · esc back · q close"}
		if m.run.State.Terminal() {
			hints[0] = "↑↓/jk scroll · pgup/pgdown page · A accept"
		}
	}
	if m.pending {
		hints[0] = "Working…"
	}
	for _, hint := range hints {
		lines = append(lines, ansix.Truncate(st.key("", hint), max(1, m.w-4), "…"))
	}
	return m.frame(lines)
}

// screenHost is the screen that draws with a jobsTabModel's frame when it is not Jobs.
type screenHost struct {
	id        screenID
	needs     int // what needs the person on it, for its tab
	keys      screenKeys
	switching bool // false while a field has the keys
}

// sized is the model in a window of w x h. Its h is the room the views and the keys work with,
// under the shared header and over the shared keys, counted as the views always counted it: with
// a row of padding above and below. The header and the keys take those two rows and
// screenChromeTop-1 more.
func (m jobsTabModel) sized(w, h int) jobsTabModel {
	m.w, m.winH = max(w, 1), max(h, 1)
	m.h = max(1, m.winH-screenChromeTop(m.winH)+1)
	return m
}

// frame puts a view's lines in the window: the shared header above them, the shared keys on the
// last row, a two-cell margin, bounded even in a terminal too small for all of it.
func (m jobsTabModel) frame(lines []string) tea.View {
	if m.winH == 0 { // never sized: its h is all there is to go on
		m.winH = m.h
	}
	st := gateStyle{m.theme}
	w := max(1, m.w-4)
	host := screenHost{id: screenJobs, needs: -1, keys: screenKeys{esc: "back"}, switching: m.modal == "" && m.detail.mode != "note"}
	if m.rows != nil {
		host.needs = jobsAttentionCount(m.rows) // as fresh as the list under it
	}
	if m.screen == 0 && m.tab == 0 {
		host.keys.esc = "close"
	}
	if m.modal != "" {
		host.keys = screenKeys{} // a form or a confirmation names its own keys
	}
	if m.host != nil {
		host = *m.host
	}
	// A view may hand over an element of several rows (a rendered panel): count rows, not elements.
	bounded := append(m.chrome.header(st, host.id, w, m.winH, host.needs), strings.Split(strings.Join(lines, "\n"), "\n")...)
	for len(bounded) < m.winH-1 {
		bounded = append(bounded, "")
	}
	bounded = append(bounded[:max(min(len(bounded), m.winH-1), 0)], m.chrome.keysLine(st, w, host.keys, host.switching))
	for i := range bounded {
		bounded[i] = ansix.Truncate("  "+bounded[i], m.w, "")
	}
	v := tea.NewView(strings.Join(bounded, "\n"))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface) // the popup's own, as on the other screens
	return v
}
func jobsTabMain() {
	home, err := os.UserHomeDir()
	if err == nil {
		m := newJobsTabModel(newJobsActions(home, jobs.Store{Root: filepath.Join(home, ".partyline", "jobs", "runs")}, nil))
		m.chrome = screenChromeHere()
		var final tea.Model
		if final, err = tea.NewProgram(m).Run(); err == nil {
			if m, ok := final.(jobsTabModel); ok {
				err = m.chrome.leave()
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, jobsText(err.Error()))
	}
}
