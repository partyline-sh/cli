package main

import (
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"
	"partyline.sh/partyline/internal/brand"
)

// The ctrl-\ menu as a Bubble Tea model: the same rows (tmuxMenuItems) and keys as before. Moving
// onto a session row previews it; an armed confirm needs its key again and any other key stands
// it down; esc, ctrl-c and ctrl-\ go back to where you started. What a pick does runs after the
// program has exited and the terminal is restored (menuModel.after), as the old reader did.

type menuActions struct {
	focus  func(paneID string)         // preview: queued in order (menuPreviewer)
	goBack func(paneID string)         // esc: focus the origin, after the menu has closed
	pick   func(it tmuxMenuItem) error // runs after the menu closes
	// refuse says why a pick is refused before it acts, or "" (the launcher cannot be closed).
	refuse func(it tmuxMenuItem) string
	// rename saves a session's name, as the launcher's r does; nil leaves r with no effect.
	rename func(it tmuxMenuItem, name string) error
	// phone turns the row's phone access on or off (menuPhoneAccess); nil leaves ⇧P with no effect.
	phone func(it tmuxMenuItem) (on bool, note string)
	// bound is what the boundary screens do; nil leaves B, ⇧A and a boundary's row with no effect.
	bound *boundaryActs
	// dispatch is what the task box does; nil leaves the box out and d with no effect.
	dispatch *menuDispatchActs
}

type menuModel struct {
	chrome       screenChrome
	webAddr      string // where the web page is served, shown beside its key (menuWebAddress)
	limits       menuQuota
	quotaChecked time.Time
	polling      bool
	motion       surfaceMotion
	act          menuActions
	items        []tmuxMenuItem
	tab          int // 0: Sessions, 1: Commands
	filter       string
	filtering    bool
	sessionSel   int
	commandSel   int
	sel          int
	armed        int     // index of a confirm item picked once; -1 when none
	keys         keyGate // when keys arrive, for confirmations (tmux_menu_confirm.go)
	origin       string
	w, h         int
	after        func() error // what to run once the program has exited
	note         string       // a refusal, shown on the hint line
	renaming     bool         // r on a session: the launcher's rename box is open
	renameBuf    string
	bui          menuBoundUI     // the boundary screens (tmux_menu_bound.go)
	subOpen      map[string]bool // panes whose handed-off work is listed (tmux_menu_accordion.go)
	disp         menuDispatch    // the task box (tmux_menu_dispatch.go)
	procs        procState       // what sessions started, from the last scan (tmux_menu_running.go)
	run          menuRunUI       // b: the running list
	closeStops   int             // while drawn: what x on the highlighted session would stop
}

// menuStatuses arrives when the session scan finishes, after the menu has painted.
type menuSessionState struct {
	status, detail, elapsed string
	model                   string // newest model in the session's history; "" keeps the spec's
	bound                   boundaryMark
	subs                    []menuSub // tmux_menu_subagents.go
	taskHeld                bool      // a task for it waits on text in its prompt (tmux_menu_dispatch_deliver.go)
	note                    string    // boundNote (tmux_menu_bound_notes.go)
	stale                   bool
	staleFor                []string // the boundaries it needs the restart for (staleGroups)
	since                   time.Time
}
type menuStatuses map[string]menuSessionState

func newMenuModel(items []tmuxMenuItem, origin string, act menuActions) menuModel {
	m := menuModel{motion: newSurfaceMotion(), act: act, items: items, armed: -1, origin: origin, w: 142, h: 43} // launcherPopupSize less the border
	for i, it := range items {
		if it.paneID != "" && it.paneID == origin {
			m.sel = i
			break
		}
	}
	for m.sel < len(items) && items[m.sel].sep {
		m.sel++
	}
	m.sessionSel = m.sel
	m.commandSel = -1
	for i, it := range items {
		if it.paneID == "" && !it.sep {
			m.commandSel = i
			break
		}
	}
	if len(m.tabItems(0)) == 0 {
		m.tab, m.sel, m.sessionSel = 1, m.commandSel, -1
	}
	return m
}

// tabItems keeps indices into items so hotkeys and confirmations share one identity.
func (m menuModel) tabItems(tab int) []int {
	var rows []int
	for i, it := range m.items {
		if tab == 0 && m.filter != "" && (it.onSessions || !strings.Contains(strings.ToLower(it.label), strings.ToLower(m.filter)) && !strings.Contains(strings.ToLower(it.engine), strings.ToLower(m.filter))) {
			continue
		}
		if (it.paneID != "" || it.onSessions) == (tab == 0) {
			rows = append(rows, i)
		}
	}
	return rows
}

// refilter selects and previews the first match, preserving item indices for hotkeys.
func (m menuModel) refilter() menuModel {
	m.sel, m.sessionSel = -1, -1
	if rows := m.tabItems(0); len(rows) > 0 {
		m.sel, m.sessionSel = rows[0], rows[0]
		if m.act.focus != nil && m.items[m.sel].paneID != "" {
			m.act.focus(m.items[m.sel].paneID)
		}
	}
	return m
}

func (m menuModel) statusCmd() tea.Cmd {
	items := slices.Clone(m.items)
	return func() tea.Msg { return tmuxSessionStatuses(items) }
}
func (m menuModel) quotaCmd() tea.Cmd {
	accounts := menuAccounts(m.items)
	return func() tea.Msg { return readMenuQuota(accounts) }
}
func (m menuModel) Init() tea.Cmd {
	return tea.Batch(m.statusCmd(), m.quotaCmd(), m.chrome.load(m.homeScreen()), loadMenuProcs)
}

func (m menuModel) move(dir int) menuModel {
	rows := m.tabItems(m.tab)
	at := 0
	for j, i := range rows {
		if i == m.sel {
			at = j
			break
		}
	}
	for range rows {
		at = (at + dir + len(rows)) % len(rows)
		m.sel = rows[at]
		if !m.items[m.sel].sep {
			if m.tab == 0 {
				m.sessionSel = m.sel
				if m.act.focus != nil && m.items[m.sel].paneID != "" {
					m.act.focus(m.items[m.sel].paneID)
				}
			} else {
				m.commandSel = m.sel
			}
			return m
		}
	}
	return m
}

// back returns focus to the pane the menu opened on, then closes.
func (m menuModel) back() (tea.Model, tea.Cmd) {
	// Not through the preview queue: that is closed, its last preview landed, before this runs.
	origin, goBack := m.origin, m.act.goBack
	m.after = func() error {
		if origin != "" && goBack != nil {
			goBack(origin)
		}
		return nil
	}
	return m, tea.Quit
}

// choose picks row i: an armed confirm needs a second pick; anything else closes and acts.
func (m menuModel) choose(i int) (tea.Model, tea.Cmd) {
	if i < 0 || i >= len(m.items) || m.items[i].sep {
		return m, nil
	}
	it := m.items[i]
	if it.paneID != "" {
		m.sessionSel = i
	} else {
		m.commandSel = i
	}
	if it.confirm {
		m.tab = 1
	}
	if (it.paneID != "") == (m.tab == 0) {
		m.sel = i
	}
	if m.act.refuse != nil {
		if why := m.act.refuse(it); why != "" {
			m.armed, m.note = -1, why
			return m, nil
		}
	}
	if it.confirm { // only armed here: y confirms it (tmux_menu_confirm.go)
		m.armed = i
		m.keys.arm()
		return m, nil
	}
	return m.pickNow(it)
}

// pickNow closes the menu and does what row it asks.
func (m menuModel) pickNow(it tmuxMenuItem) (tea.Model, tea.Cmd) {
	pick := m.act.pick
	m.after = func() error { return pick(it) }
	return m, tea.Quit
}

func (m menuModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case screenChromeLoaded, screenChromeTick:
		cmd, _ := m.chrome.update(m.homeScreen(), msg)
		return m, cmd
	case menuQuota:
		m.limits = msg
		m.quotaChecked = time.Now()
	case menuStatuses:
		applyMenuStatuses(m.items, msg)
		m = m.regroup()
		if held := menuTaskHeld(m.items, msg); held != "" && m.note == "" {
			m.note = held
		}
	case boundMsg:
		return m.boundUpdate(msg)
	case menuProcs:
		return m.applyProcs(procState(msg)), nil
	case menuRunDone:
		return m.runDone(msg), nil
	case tea.PasteMsg, dispatchDone, dispatchModels, dispatchFolderRows:
		if _, pasted := msg.(tea.PasteMsg); pasted { // a paste confirms nothing, and stands any confirm down
			m.armed, m.bui.armed = -1, ""
		}
		if m.act.dispatch != nil {
			return m.dispatchUpdate(msg)
		}
	case tea.MouseClickMsg:
		return m.click(msg)
	case tea.KeyPressMsg:
		m.note = ""
		m.keys.noteKey(msg)
		// A pending confirm is done only by y, typed by a hand after the prompt has been up; every
		// other key, on any screen, stands it down. x, ⇧A, esc, x must not close the session, and
		// neither may x x, a held x or a pasted "xy".
		pending := m.armed
		m.armed = -1
		if pending >= 0 && pending < len(m.items) && msg.Text == menuConfirmKey && m.bui.screen == bsNone && !m.renaming && !m.disp.focus && !m.filtering {
			if !m.keys.deliberate() {
				m.armed, m.note = pending, tooSoon
				return m, nil
			}
			if m.act.refuse != nil {
				if why := m.act.refuse(m.items[pending]); why != "" {
					m.note = why
					return m, nil
				}
			}
			return m.pickNow(m.items[pending])
		}
		if m.renaming {
			return m.updateRename(msg)
		}
		if m.run.open {
			return m.runKey(msg)
		}
		if m.bui.screen != bsNone {
			return m.boundKey(msg)
		}
		if m.disp.focus {
			return m.widgetKey(msg) // the new-session form has every key
		}
		if msg.String() == "esc" && (m.filtering || m.filter != "") {
			m.filter, m.filtering, m.armed = "", false, -1
			selected := m.sel
			m = m.refilter()
			if m.tab == 1 {
				m.sel = selected
			}
			return m, nil
		}
		if m.filtering {
			switch msg.String() {
			case "enter":
				m.filtering = false
				return m, nil
			case "backspace":
				r := []rune(m.filter)
				if len(r) > 0 {
					m.filter = string(r[:len(r)-1])
				}
				return m.refilter(), nil
			case "ctrl+c", "ctrl+\\":
				return m.back()
			default:
				if msg.Text != "" {
					m.filter += msg.Text
					return m.refilter(), nil
				}
				return m, nil
			}
		}
		if quit, taken := m.chrome.switchKey(screenSessions, msg.String()); taken {
			if quit {
				return m.back() // as esc: the pane the menu opened on, then the screen asked for
			}
			return m, nil
		}
		if msg.Text == menuPhoneKey && m.tab == 0 && m.act.phone != nil {
			m = m.togglePhone()
			return m, nil
		}
		if msg.Text == menuRunKey && m.tab == 0 { // taken before the hotkeys: b is no command's key
			m, _ = m.runOpen()
			return m, nil
		}
		nm, cmd, taken := m.refusedKey(msg)
		if taken {
			return nm, cmd
		}
		m = nm
		if nm, cmd, taken := m.boundListKey(msg); taken {
			return nm, cmd
		}
		if msg.Text == menuDispatchKey && m.dispatchShown() {
			return m.widgetOpen()
		}
		if nm, taken := m.subsKey(msg); taken {
			return nm, nil
		}
		switch k := msg.String(); k {
		case "/":
			if m.tab == 1 {
				m.commandSel = m.sel
			}
			m.tab, m.filtering, m.armed = 0, true, -1
			return m.refilter(), nil
		case "tab", "shift+tab":
			if m.tab == 0 {
				m.sessionSel = m.sel
			} else {
				m.commandSel = m.sel
			}
			m.tab = 1 - m.tab
			m.sel = m.sessionSel
			if m.tab == 1 {
				m.sel = m.commandSel
			}
			m.armed = -1
			return m, nil
		case "up", "left":
			// Moving stands an armed confirm down: x, an arrow, x must not close the next session.
			m.armed = -1
			return m.move(-1), nil
		case "down", "right":
			m.armed = -1
			return m.move(+1), nil
		case "esc", "ctrl+c", "ctrl+\\":
			return m.back()
		case "enter":
			return m.choose(m.sel)
		case "r":
			// On Sessions, r renames the highlighted session, as in the launcher (ctrl-\ o); on
			// Commands it stays the relay's hotkey.
			if m.tab == 0 && m.act.rename != nil && m.sel >= 0 && m.sel < len(m.items) && m.items[m.sel].paneID != "" {
				m.renaming, m.renameBuf, m.armed = true, m.items[m.sel].label, -1
				return m, nil
			}
			fallthrough
		default:
			for i, it := range m.items {
				if t := msg.Text; t != "" && ((it.key != "" && t == it.key) || (it.alt != "" && t == it.alt)) {
					return m.choose(i) // a confirm row is armed again, never done

				}
			}
		}
	}
	return m, nil
}

// updateRename edits the name in the rename box; ⏎ saves it (empty resets), esc cancels.
func (m menuModel) updateRename(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc", "ctrl+c":
		m.renaming, m.renameBuf = false, ""
	case "enter":
		name := strings.TrimSpace(m.renameBuf)
		m.renaming, m.renameBuf = false, ""
		if err := m.act.rename(m.items[m.sel], name); err != nil {
			m.note = "not renamed: " + err.Error()
			return m, nil
		}
		if name != "" {
			m.items[m.sel].label = name
		}
		m.note = "✓ renamed"
		if name == "" {
			m.note = "✓ name cleared"
		}
	case "backspace":
		if r := []rune(m.renameBuf); len(r) > 0 {
			m.renameBuf = string(r[:len(r)-1])
		}
	case "ctrl+u":
		m.renameBuf = ""
	default:
		if k.Text != "" {
			m.renameBuf += k.Text
		}
	}
	return m, nil
}

func (m menuModel) View() tea.View {
	if m.bui.screen != bsNone {
		return m.boundView()
	}
	if m.renaming {
		st := gateStyle{m.motion.theme()}
		v := tea.NewView(modalBox(st, max(m.w, 40), max(m.h, 8), " rename session ", renameModalLines(m.items[m.sel].label, m.renameBuf)))
		v.AltScreen = true
		v.BackgroundColor = lipgloss.Color(st.th.Surface)
		return v
	}
	if m.run.open {
		return m.runView(gateStyle{m.motion.theme()})
	}
	m, all, _ := m.tabView()
	st := gateStyle{m.motion.theme()}
	// One cell of margin beside the cell every row starts with: the window's two-cell margin.
	w := max(m.w-3, 30)
	header := m.chrome.header(st, screenSessions, w-1, m.h, menuWaiting(all))
	// Under the shared header: the limits, the tabs, the rows. Then a rule, this screen's keys and
	// the shared keys. A list that does not fit gives up one row per ↑/↓ more marker it shows.
	h := m.h - len(header)
	lay, boxRows := m.bodyLayout(st, all, w, h)
	body := lay.lines
	hint := screenHints(st, w-1, "↑↓ move", "⏎ open", "1-9 jump", "r rename", brand.ShiftKey(menuPhoneKey)+" phone", menuRunKey+" running", "x close tab", "tab commands", m.boundHint(), m.dispatchHint(boxRows))
	if m.tab == 0 && m.sel >= 0 && m.sel < len(m.items) && m.items[m.sel].head != nil {
		hint = screenHints(st, w-1, "↑↓ move", "⏎ open boundary", "n new session here", "e edit", brand.ShiftKey(menuNewBoundaryKey)+" new boundary")
	}
	keys := screenKeys{search: true, esc: "close"}
	if m.tab == 1 {
		hint = screenHints(st, w-1, "↑↓ move", "⏎ run", "tab sessions")
	}
	if m.filtering {
		hint, keys = screenHints(st, w-1, "type to filter", "⏎ done"), screenKeys{esc: "clear"}
	}
	panel, drawn := m.widgetPanel(st)
	if m.disp.focus && m.dispatchShown() {
		hint, keys = screenHints(st, w-1, m.widgetHints()...), screenKeys{esc: "cancel"}
		if !drawn { // no room for the form: the task is typed here
			hint = []string{m.dispatchInput(st, w-1)}
		}
	}
	var above []string // a note of two lines puts its first above the rule (a refused launch)
	if first, second, two := strings.Cut(m.note, "\n"); two {
		above = []string{" " + st.fg(st.th.Danger).Render(runewidth.Truncate(first, w-1, "…"))}
		hint = []string{st.text(runewidth.Truncate(second, w-1, "…"))}
	} else if m.note != "" {
		hint = []string{st.text(runewidth.Truncate(m.note, w-1, "…"))}
	} else if left := menuLeftLine(m.procs); left != "" && m.tab == 0 && !m.filtering && !m.disp.focus {
		above = []string{" " + st.warn(runewidth.Truncate(left, w-1, "…"))}
	}
	lines := body
	for i := range header {
		header[i] = " " + header[i]
	}
	lines = append(header, lines...)
	// The keys stay on the last rows whatever the list's length, and the task box above them.
	for len(lines) < m.h-3-boxRows-len(above) {
		lines = append(lines, "")
	}
	lines = append(lines[:max(min(len(lines), m.h-3-boxRows-len(above)), 0)], above...)
	if boxRows > 0 {
		lines = append(lines, m.dispatchBox(st, w, boxRows)...)
	}
	lines = append(lines, " "+st.fg(st.th.Rule).Render(strings.Repeat("─", w-1)), " "+hint[0], " "+m.chrome.keysLine(st, w-1, keys, !m.filtering && !m.disp.focus))
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	if drawn && m.dispatchShown() {
		lines = panel.over(st, lines)
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	if m.clickable() {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

// menuRow is one row: the hotkey or window number in the accent, the label, and a session's status
// on the right; the selected row on the raised background, keeping its number.
func menuRow(st gateStyle, it tmuxMenuItem, selected, armed bool, w int, motion ...surfaceMotion) string {
	return menuRowIn(st, it, selected, armed, menuTableFor([]tmuxMenuItem{it}, w), w, motion...)
}

// menuRowIn is menuRow with a session row laid out in the list's table t.
func menuRowIn(st gateStyle, it tmuxMenuItem, selected, armed bool, t menuTable, w int, motion ...surfaceMotion) string {
	if it.sep {
		return " " + st.fg(st.th.Muted).Bold(true).Render(it.label) + "  " + st.fg(st.th.Rule).Render(strings.Repeat("─", max(0, w-lipgloss.Width(it.label)-4)))
	}
	if it.paneID != "" {
		return compactSessionRow(st, it, selected, t, w, motion...)
	}
	if it.head != nil {
		var signal surfaceMotion
		if len(motion) > 0 {
			signal = motion[0]
		}
		return menuHeadRow(st, it, selected, w, signal)
	}
	num := it.num
	if it.key != "" {
		num = brand.ShiftKey(it.key) // ⇧N: the only sign the key needs shift
	}
	label := it.label
	if armed {
		// First, so a long label cannot clip the one thing the row has to say now.
		label = "sure? press " + menuConfirmKey + " — " + it.label
	}
	textW := max(w-6, 10)
	body := runewidth.FillRight(runewidth.Truncate(label, textW, "…"), textW)
	if selected {
		line := "▎" + runewidth.FillRight(num, 2) + "  " + body
		return lipgloss.NewStyle().Background(lipgloss.Color(st.th.Raised)).Foreground(lipgloss.Color(st.th.Text)).Bold(true).Width(w).Render(line)
	}
	return " " + st.fg(st.th.Focus).Bold(true).Render(runewidth.FillRight(num, 2)) + "  " + st.text(body)
}

// Keep terminal control characters and long values inside their own cell.
func menuCell(value string, width int) string {
	value = oneRow(chatSafe(value))
	return runewidth.FillRight(runewidth.Truncate(value, width, "…"), width)
}

// Any Claude family, not a fixed list: a new family name otherwise printed as its raw id.
var claudeMenuModel = regexp.MustCompile(`^claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?$|^(opus|sonnet|haiku)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?$`)

// shortModel is a model's name as the lists show it: "opus 4.8" for claude-opus-4-8.
func shortModel(model string) string {
	if m := claudeMenuModel.FindStringSubmatch(model); m != nil {
		if m[1] == "" {
			m = m[3:] // the bare "opus-4-8" form
		}
		version := m[2]
		if m[3] != "" {
			version += "." + m[3]
		}
		return m[1] + " " + version
	}
	return model
}

func menuModelName(it tmuxMenuItem) string {
	if model := shortModel(it.model); model != "" {
		return model
	}
	return it.engine
}

// menuPreviewer applies focus commands on one goroutine, in the order they were asked for, so
// arrowing quickly ends on the last row instead of whichever command happened to finish last.
type menuPreviewer struct {
	queue chan string
	done  chan struct{}
}

func newMenuPreviewer(focus func(string)) *menuPreviewer {
	p := &menuPreviewer{queue: make(chan string, 64), done: make(chan struct{})}
	go func() {
		defer close(p.done)
		for id := range p.queue {
			focus(id)
		}
	}()
	return p
}

func (p *menuPreviewer) focus(id string) {
	select {
	case p.queue <- id:
	default: // a full queue drops the oldest so the newest still lands
		select {
		case <-p.queue:
		default:
		}
		p.queue <- id
	}
}

// close stops taking previews and waits for the queued ones to finish.
func (p *menuPreviewer) close() {
	close(p.queue)
	<-p.done
}
