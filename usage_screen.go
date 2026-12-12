package main

import (
	"errors"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The Usage screen of the one window (U): today and the week, a bar per day, the top projects,
// models and sessions, and the accounts' limits. It reads the usage index through the functions
// `ptln usage` reports with (usage_screen_data.go) and never reads a history file itself: it draws
// what the index holds at once, then advances the index in a command and draws again.

// usageScreenActions are what the screen does; tests replace them.
type usageScreenActions struct {
	read func(advance bool) (usageScreenData, error)
	now  func() time.Time
	// open lists the sessions open in Partyline at this moment, for ⏎: what the last reading said
	// may be a quarter of a minute old. nil trusts the reading.
	open func() map[string]bool
}

// usageScreenRead is one reading: advanced says the history was read for it.
type usageScreenRead struct {
	data     usageScreenData
	err      error
	advanced bool
}

type usageScreenTick struct{}

// usageScreenEvery is how often the index is advanced again while the screen stays open.
const usageScreenEvery = 15 * time.Second

type usageScreenModel struct {
	chrome   screenChrome
	act      usageScreenActions
	w, h     int
	data     usageScreenData
	loaded   bool   // a reading has arrived
	indexing bool   // the history is being read now
	failed   string // why the last reading failed
	sel      int    // the selected row of the session list
	selID    string // that row's session, so the cursor stays on it when a reading reorders the list
	note     string // what ⏎ could not do, until the next key
	shown    int    // how many session rows the last layout drew; 0 when the list is dropped
	// pick is the session ⏎ asked for: the program quits, and its opener switches to it.
	pick *usageLine
	// The indexing animation (usage_screen_anim.go): frames are running, how many have been
	// drawn, and the motion preference that keeps it still.
	animating bool
	frames    int
	still     bool
}

func newUsageScreenModel(act usageScreenActions) usageScreenModel {
	return usageScreenModel{act: act, w: 80, h: 24, still: loadMotionPrefs().Still}
}

func (m usageScreenModel) read(advance bool) tea.Cmd {
	return func() tea.Msg {
		d, err := m.act.read(advance)
		return usageScreenRead{data: d, err: err, advanced: advance}
	}
}

func (m usageScreenModel) Init() tea.Cmd {
	return tea.Batch(m.chrome.load(screenUsage), m.read(false))
}

func (m usageScreenModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case screenChromeLoaded, screenChromeTick:
		cmd, _ := m.chrome.update(screenUsage, msg)
		return m, cmd
	case tea.WindowSizeMsg:
		m.w, m.h = v.Width, v.Height
		return m.fit(), nil
	case usageScreenRead:
		m.failed = ""
		if v.err != nil {
			// Said on the screen, and tried again: a reading that failed once is not the end of it.
			m.failed, m.indexing = "the usage index could not be read: "+v.err.Error(), false
			return m, tea.Tick(usageScreenEvery, func(time.Time) tea.Msg { return usageScreenTick{} })
		}
		m.data, m.loaded = v.data, true
		// The first reading is what the index already held: now read what is new. A reading that
		// ran out of time continues at once; a complete one waits before looking again.
		if !v.advanced || !v.data.complete {
			m.indexing = true
			m, frames := m.fit().animate()
			return m, tea.Batch(m.read(true), frames)
		}
		m.indexing = false
		return m.fit(), tea.Tick(usageScreenEvery, func(time.Time) tea.Msg { return usageScreenTick{} })
	case usageScreenTick:
		m.indexing = true
		m, frames := m.animate()
		return m, tea.Batch(m.read(true), frames)
	case usageScreenFrame:
		return m.frame()
	case tea.KeyPressMsg:
		return m.key(v)
	}
	return m, nil
}

func (m usageScreenModel) key(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if quit, taken := m.chrome.switchKey(screenUsage, k.String()); taken {
		if quit {
			return m, tea.Quit
		}
		return m, nil
	}
	if cmd, taken := m.chrome.webKey(k.String()); taken {
		return m, cmd
	}
	m.note = ""
	switch k.String() {
	case "esc", "q", "ctrl+c":
		return m, tea.Quit
	case "up", "k":
		m.sel = max(m.sel-1, 0)
		m.selID = m.rowID(m.sel)
	case "down", "j":
		m.sel = min(m.sel+1, max(m.shown-1, 0))
		m.selID = m.rowID(m.sel)
	case "enter":
		// The row is the one drawn under the cursor, found by its session, not by its place. A row
		// that is not an open session does nothing; the hint under the lists says so.
		row, ok := m.selected()
		if !ok || !m.data.isOpen(row) {
			return m, nil
		}
		if m.act.open != nil {
			if now := (usageScreenData{open: m.act.open()}); !now.isOpen(row) {
				m.data.open = now.open
				m.note = "that session is no longer open in Partyline"
				return m, nil
			}
		}
		m.pick = &row
		return m, tea.Quit
	}
	return m, nil
}

// rowID names the session of row i of the list as drawn, "" when there is none.
func (m usageScreenModel) rowID(i int) string {
	if i < 0 || i >= m.shown || i >= len(m.data.session.Rows) {
		return ""
	}
	r := m.data.session.Rows[i]
	return usageOpenKey(r.Engine, r.Key)
}

// selected is the session row the cursor is on, when the list is drawn.
func (m usageScreenModel) selected() (usageLine, bool) {
	if m.sel < 0 || m.sel >= m.shown || m.sel >= len(m.data.session.Rows) {
		return usageLine{}, false
	}
	return m.data.session.Rows[m.sel], true
}

// usageScreenWhyNot says why ⏎ does nothing on a row.
func usageScreenWhyNot(row usageLine) string {
	switch {
	case row.Loop != "":
		return "⏎ does nothing: a loop is not a session"
	case row.Job != "":
		return "⏎ does nothing: a job is not a session"
	}
	return "⏎ does nothing: that session is not open"
}

// fit works out how many session rows the layout draws at this size and keeps the cursor on one.
func (m usageScreenModel) fit() usageScreenModel {
	m.shown = m.layout().sessions
	m.sel = max(min(m.sel, m.shown-1), 0)
	// A reading may have reordered the list: the cursor goes with its session while that is drawn.
	for i := 0; i < m.shown && m.selID != ""; i++ {
		if m.rowID(i) == m.selID {
			m.sel = i
		}
	}
	m.selID = m.rowID(m.sel)
	return m
}

// usageScreenMain runs the screen inside its popup (`ptln tmux --usage-tui`).
func usageScreenMain() error {
	m := newUsageScreenModel(usageScreenActions{read: usageScreenReadIndex, now: time.Now, open: func() map[string]bool { return usageScreenOpen() }})
	m.chrome = screenChromeHere()
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return err
	}
	done, ok := final.(usageScreenModel)
	if !ok {
		return nil
	}
	if done.pick != nil {
		// Closed in the moment since ⏎ checked: said on the status line, not as a failure of the popup.
		if err := usageSwitchSession(done.pick.Engine, done.pick.Key); errors.Is(err, errUsageSessionNotOpen) {
			_ = tmuxCmd("display-message", "Usage: "+err.Error()).Run()
			return nil
		} else if err != nil {
			return err
		}
		return nil
	}
	return done.chrome.leave()
}

// usagePopupCommand is the Usage screen's display-popup, the size of the other screens.
func usagePopupCommand(self string, cols, rows int) []string {
	w, h := launcherPopupSize(cols, rows)
	return []string{"display-popup", "-E", "-w", strconv.Itoa(w), "-h", strconv.Itoa(h),
		"-T", "#[align=centre fg=" + tmuxTheme().Focus + ",bold] ☎ usage ", self, "tmux", "--usage-tui"}
}
