package main

import (
	"fmt"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
)

// What sessions started, on the Sessions tab: each row says "N running · :port" from the last scan
// (proc_watch.go), b opens that session's list with a Stop per item and Stop all, and a line under
// the rows names what closed sessions left running, which b opens where a row has nothing. Stopping
// asks for y, as every destructive key here does (tmux_menu_confirm.go). Folder and compose matches
// stop only when picked one by one, never by Stop all.

const menuRunKey = "b"

// menuProcs is the lists as the last scan left them, read after the menu has painted.
type menuProcs procState

// menuRunDone is a stop's results, with the lists after it.
type menuRunDone struct {
	results []procStopped
	st      procState
}

type menuRunRow struct {
	session string
	e       procEntry
	all     bool // Stop all
	toLeft  bool // the closed sessions' list
}

// menuRunUI is the running list over the Sessions tab.
type menuRunUI struct {
	open, left, busy bool
	pane, title      string
	rows             []menuRunRow
	sel, armed       int
	note             string
}

func loadMenuProcs() tea.Msg { return menuProcs(procLoad()) }

// applyProcs puts each session row's running summary on it.
func (m menuModel) applyProcs(st procState) menuModel {
	m.procs = st
	for i, it := range m.items {
		if it.paneID == "" {
			continue
		}
		m.items[i].running, m.items[i].runningStop = "", 0
		for _, s := range st.Sessions {
			if s.Pane == it.paneID && s.open() && len(s.Entries) > 0 {
				var ports []int
				for _, e := range s.Entries {
					for _, p := range e.Ports {
						ports = addPort(ports, p)
					}
				}
				text := strconv.Itoa(len(s.Entries)) + " running"
				if len(ports) > 0 {
					text += " · " + psPorts(ports)
				}
				stop, _ := procStoppable(s.Entries)
				m.items[i].running, m.items[i].runningStop = text, len(stop)
			}
		}
	}
	if m.run.open {
		m = m.runFill()
	}
	return m
}

// menuLeftLine is the line under the rows when closed sessions left something running.
func menuLeftLine(st procState) string {
	n := 0
	for _, s := range procLeft(st) {
		n += len(s.Entries)
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("‼ %d left running from closed sessions · %s to review", n, menuRunKey)
}

// runOpen is b: the highlighted session's list, or what closed sessions left when it has nothing.
func (m menuModel) runOpen() (menuModel, bool) {
	m.run = menuRunUI{armed: -1}
	if m.sel >= 0 && m.sel < len(m.items) && m.items[m.sel].running != "" {
		m.run.open, m.run.pane, m.run.title = true, m.items[m.sel].paneID, m.items[m.sel].label
	} else if menuLeftLine(m.procs) != "" {
		m.run.open, m.run.left, m.run.title = true, true, "left running"
	} else {
		m.note = "nothing running that this session started, and nothing left running"
		return m, true
	}
	return m.runFill(), true
}

// runFill builds the list's rows from the lists.
func (m menuModel) runFill() menuModel {
	var rows []menuRunRow
	var entries []procEntry
	for _, s := range m.procs.Sessions {
		if (m.run.left && !s.open()) || (!m.run.left && s.open() && s.Pane == m.run.pane) {
			for _, e := range s.Entries {
				rows, entries = append(rows, menuRunRow{session: s.Name, e: e}), append(entries, e)
			}
		}
	}
	if stop, _ := procStoppable(entries); len(stop) > 0 {
		rows = append(rows, menuRunRow{all: true})
	}
	if !m.run.left && menuLeftLine(m.procs) != "" {
		rows = append(rows, menuRunRow{toLeft: true})
	}
	m.run.rows = rows
	m.run.sel = min(m.run.sel, max(len(rows)-1, 0))
	if len(rows) == 0 {
		m.run.open = false
	}
	return m
}

func (r menuRunRow) chosen(rows []menuRunRow) []procEntry {
	if !r.all {
		return []procEntry{r.e}
	}
	var all []procEntry
	for _, x := range rows {
		if !x.all && !x.toLeft {
			all = append(all, x.e)
		}
	}
	stop, _ := procStoppable(all)
	return stop
}

func (m menuModel) runKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	armed := m.run.armed
	m.run.armed = -1
	if m.run.busy {
		return m, nil
	}
	if armed >= 0 && k.Text == menuConfirmKey {
		if !m.keys.deliberate() {
			m.run.armed, m.run.note = armed, tooSoon
			return m, nil
		}
		chosen := m.run.rows[armed].chosen(m.run.rows)
		m.run.busy, m.run.note = true, "stopping…"
		return m, func() tea.Msg {
			// Authorised against a fresh scan; each identity is checked again before its signal.
			st, _ := procScanNow(time.Now())
			ok, _ := procAuthorize(st, chosen, false)
			results := procStop(ok)
			st, _ = procScanNow(time.Now())
			return menuRunDone{results: results, st: st}
		}
	}
	m.run.note = ""
	switch k.String() {
	case "esc", "q", "ctrl+c", menuRunKey:
		m.run.open = false
	case "up", "k":
		m.run.sel = max(m.run.sel-1, 0)
	case "down", "j":
		m.run.sel = min(m.run.sel+1, len(m.run.rows)-1)
	case "enter", "s":
		r := m.run.rows[m.run.sel]
		if r.toLeft {
			m.run = menuRunUI{open: true, left: true, title: "left running", armed: -1}
			return m.runFill(), nil
		}
		m.run.armed = m.run.sel
		m.keys.arm()
	}
	return m, nil
}

// runDone reports a stop on the list and refreshes the rows.
func (m menuModel) runDone(d menuRunDone) menuModel {
	m.run.busy = false
	stopped, gone := 0, 0
	for _, r := range d.results {
		if r.How != "" {
			stopped++
		} else if r.Gone {
			gone++
		}
	}
	note := fmt.Sprintf("✓ stopped %d · %s", stopped, procFreed(d.results))
	if gone > 0 {
		note += fmt.Sprintf(" · %d already gone", gone)
	}
	m = m.applyProcs(d.st)
	m.run.note = note
	return m
}
