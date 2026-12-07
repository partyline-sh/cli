package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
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
	bound *menuBoundActs
}

type menuModel struct {
	chrome       screenChrome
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
	armed        int // index of a confirm item picked once; -1 when none
	origin       string
	w, h         int
	after        func() error // what to run once the program has exited
	note         string       // a refusal, shown on the hint line
	renaming     bool         // r on a session: the launcher's rename box is open
	renameBuf    string
	bui          menuBoundUI // the boundary screens (tmux_menu_bound.go)
}

// menuStatuses arrives when the session scan finishes, after the menu has painted.
type menuSessionState struct {
	status, detail, elapsed string
	model                   string // newest model in the session's history; "" keeps the spec's
	bound                   boundaryMark
	note                    string // boundNote (tmux_menu_bound_notes.go)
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
	return tea.Batch(m.statusCmd(), m.quotaCmd(), m.chrome.load(screenSessions))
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
	if it.confirm && m.armed != i {
		m.armed = i
		return m, nil
	}
	pick := m.act.pick
	m.after = func() error { return pick(it) }
	return m, tea.Quit
}

func (m menuModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case screenChromeLoaded, screenChromeTick:
		cmd, _ := m.chrome.update(screenSessions, msg)
		return m, cmd
	case menuQuota:
		m.limits = msg
		m.quotaChecked = time.Now()
	case menuStatuses:
		applyMenuStatuses(m.items, msg)
		m = m.regroup()
	case boundMsg:
		return m.boundUpdate(msg)
	case tea.KeyPressMsg:
		m.note = ""
		// A pending confirm is kept only by its own key again (below): every other key, on any
		// screen, stands it down. x, ⇧A, esc, x must not close the session.
		pending := m.armed
		m.armed = -1
		if m.renaming {
			return m.updateRename(msg)
		}
		if m.bui.screen != bsNone {
			return m.boundKey(msg)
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
		if nm, cmd, taken := m.boundListKey(msg); taken {
			return nm, cmd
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
					m.armed = pending // choose acts when this is the armed row's key again
					return m.choose(i)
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
	all := m.items
	indices := m.tabItems(m.tab)
	m.items = nil
	selection, armed := -1, -1
	for j, i := range indices {
		m.items = append(m.items, all[i])
		if i == m.sel {
			selection = j
		}
		if i == m.armed {
			armed = j
		}
	}
	m.sel, m.armed = selection, armed
	st := gateStyle{m.motion.theme()}
	// One cell of margin beside the cell every row starts with: the window's two-cell margin.
	w := max(m.w-3, 30)
	header := m.chrome.header(st, screenSessions, w-1, m.h, menuWaiting(all))
	// Under the shared header: the limits, the tabs, the rows. Then a rule, this screen's keys and
	// the shared keys. A list that does not fit gives up one row per ↑/↓ more marker it shows.
	h := m.h - len(header)
	var b strings.Builder
	// A heading, not a second tab bar: the shared strip above already has one, and two rows of
	// tabs with a rule under each read as two menus. tab still turns the page.
	tabs := " " + st.section("Open tabs") + "  " + st.muted("tab commands")
	if m.tab == 1 {
		tabs = " " + st.section("Commands") + "  " + st.muted("tab open tabs")
	}
	if m.tab == 0 && (m.filtering || m.filter != "") {
		tabs += "  / " + m.filter
	}
	reserve := 4 // the heading, then the rule, this screen's keys and the shared keys
	if len(m.limits) > 0 && h >= 10 {
		labelW := 8
		for _, r := range m.limits {
			labelW = max(labelW, min(24, runewidth.StringWidth(r.Label)))
		}
		labelW = min(labelW, max(8, w-50))
		b.WriteString(ansix.Truncate(" "+st.section(menuCell("Limits", labelW))+"  "+st.muted(menuCell("week left", 16)+"  "+menuCell("resets", 11)+"  5-hour left"), w, "…") + "\n")
		reserve++
		now := time.Now()
		for i, r := range m.limits {
			if reserve >= h-4 {
				b.WriteString(fmt.Sprintf(" +%d more account(s)\n", len(m.limits)-i))
				reserve++
				break
			}
			b.WriteString(ansix.Truncate(" "+r.line(st, now, labelW), w, "…") + "\n")
			reserve++
		}
	}
	summary := menuSummary(all)
	if summary != "" && lipgloss.Width(tabs)+len([]rune(summary))+2 <= w {
		tabs += strings.Repeat(" ", w-lipgloss.Width(tabs)-lipgloss.Width(summary)) + st.muted(summary)
	}
	b.WriteString(ansix.Truncate(tabs, w, "…") + "\n")
	if m.tab == 0 && h >= 10 { // on Commands the entry itself is listed
		b.WriteString(ansix.Truncate(" "+st.key(menuWebPageKey, "web page: usage in your browser"), w, "…") + "\n")
		reserve++
	}
	if m.tab == 1 && m.sessionSel >= 0 && m.sessionSel < len(all) && all[m.sessionSel].paneID != "" {
		it := all[m.sessionSel]
		b.WriteString(" " + st.muted(runewidth.Truncate("for #"+it.num+" "+it.label, w-1, "…")) + "\n")
		reserve++
	}
	if m.tab == 0 && m.sel >= 0 && m.sel < len(m.items) && m.items[m.sel].bound.in {
		b.WriteString(" " + menuBoundaryDetail(st, m.items[m.sel], m.motion, w-1) + "\n")
		reserve++
	}
	if len(m.items) == 0 {
		empty := " no sessions yet"
		if m.filter != "" {
			empty = " no session matches"
		}
		b.WriteString(st.muted(empty) + "\n")
	}

	body := h - reserve
	start, end := 0, len(m.items)
	if len(m.items) > body {
		for markers := 1; markers <= 2; markers++ {
			// At least one item row: menuWindow gives back the whole list when it has none to fill.
			start, end = menuWindow(m.items, m.sel, max(body-markers, 1)+3) // menuWindow keeps 3 rows back itself
			drawn := 0
			if start > 0 {
				drawn++
			}
			if end < len(m.items) {
				drawn++
			}
			if drawn <= markers {
				break
			}
		}
	}
	if start > 0 {
		b.WriteString(st.faint("  ↑ more") + "\n")
	}
	for i := start; i < end; i++ {
		b.WriteString(menuRow(st, m.items[i], i == m.sel, i == m.armed, w, m.motion) + "\n")
	}
	if end < len(m.items) {
		b.WriteString(st.faint("  ↓ more") + "\n")
	}
	hint := screenHints(st, w-1, "↑↓ move", "⏎ open", "1-9 jump", "r rename", brand.ShiftKey(menuPhoneKey)+" phone", "x close tab", "tab commands", m.boundHint())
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
	if m.note != "" {
		hint = []string{st.text(runewidth.Truncate(m.note, w-1, "…"))}
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	for i := range header {
		header[i] = " " + header[i]
	}
	lines = append(header, lines...)
	// The keys stay on the last rows whatever the list's length.
	for len(lines) < m.h-3 {
		lines = append(lines, "")
	}
	lines = append(lines[:max(min(len(lines), m.h-3), 0)], " "+st.fg(st.th.Rule).Render(strings.Repeat("─", w-1)), " "+hint[0], " "+m.chrome.keysLine(st, w-1, keys, !m.filtering))
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	return v
}

// menuRow is one row: the hotkey or window number in the accent, the label, and a session's status
// on the right; the selected row on the raised background, keeping its number.
func menuRow(st gateStyle, it tmuxMenuItem, selected, armed bool, w int, motion ...surfaceMotion) string {
	if it.sep {
		return " " + st.fg(st.th.Muted).Bold(true).Render(it.label) + "  " + st.fg(st.th.Rule).Render(strings.Repeat("─", max(0, w-lipgloss.Width(it.label)-4)))
	}
	if it.paneID != "" {
		return compactSessionRow(st, it, selected, w, motion...)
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
		label = "sure? press " + brand.ShiftKey(it.key) + " again — " + it.label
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
func compactSessionRow(st gateStyle, it tmuxMenuItem, selected bool, w int, motion ...surfaceMotion) string {
	dir := tildeHome(it.dir)
	var signal surfaceMotion
	if len(motion) > 0 {
		signal = motion[0]
	}
	color, marker, status := st.th.Muted, " ", ""
	if selected {
		marker = "▎"
	}
	switch it.status {
	case "waiting":
		color, marker, status = st.th.Warning, "▌", "needs you"
		if !it.since.IsZero() && !it.since.After(time.Now()) {
			age := tabAge(time.Since(it.since))
			if it.observed {
				status += " · ≥" + age
			} else {
				status += " · asked " + age + " ago"
			}
		}
	case "active":
		spinner := tabSpinner[signal.frame%len(tabSpinner)]
		if signal.prefs.ASCII {
			spinner = string("|/-\\"[signal.frame%4])
		}
		color, status = st.th.Success, spinner+" working"
		if it.elapsed != "" {
			status += " " + it.elapsed
		} else if !it.since.IsZero() && !it.since.After(time.Now()) {
			status += " ≥" + tabAge(time.Since(it.since))
		}
		if it.activity != "" {
			status += " · " + it.activity
		}
	}
	nameW := min(21, max(8, w/5))
	dirW := min(30, max(8, w/4))
	modelW := min(14, max(7, w/9)) // "gpt-6.2-astra" is 13
	if w < 62 {
		dirW = 0
	}
	if w < 42 {
		modelW = 0
	}
	paint := func(text, tint string, bold bool) string {
		style := st.fg(tint).Bold(bold)
		if selected {
			style = style.Background(lipgloss.Color(st.th.Raised))
		}
		return style.Render(text)
	}
	nameColor := st.th.Muted
	if status != "" {
		nameColor = st.th.Text
	}
	line := paint(marker+menuPhoneGlyph(it, signal)+menuCell(it.num, max(2, runewidth.StringWidth(it.num)))+" ", color, false) + paint(menuCell(it.label, nameW)+" ", nameColor, status != "")
	if dirW > 0 {
		line += paint(menuCell(dir, dirW)+" ", st.th.Muted, false)
	}
	if modelW > 0 {
		line += paint(menuCell(menuModelName(it), modelW)+" ", st.th.Muted, false)
	}
	color, status = menuBoundaryStatus(st, it, signal, color, status) // the lock, after the name is drawn
	remain := w - lipgloss.Width(line)
	if remain > 0 {
		line += paint(menuCell(status, remain), color, false)
	}
	return ansix.Truncate(line, w, "…")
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
