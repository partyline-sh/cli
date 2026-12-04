package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"

	uitheme "partyline.sh/partyline/internal/theme"
)

// The Loops board's model and screens. It decides nothing: `a` on a card that needs you opens the
// approval popup, where the gate's checks and the confirmation apply.

type tabActions struct {
	rows    func(now time.Time) []tabRow
	allRows func(now time.Time) []tabRow // with the older finished loops; nil leaves o with no effect
	detail  func(row tabRow) string
	gateRun func(tabRow) error
	now     func() time.Time
	// remove deletes a loop, or its batch, for good (loop_delete.go); nil leaves d with no effect.
	remove func(id string) error
	target func(id string) (string, error) // what removing id deletes, in words
}

type tabModel struct {
	editor      *tabLoopEditor
	motion      surfaceMotion
	act         tabActions
	rows        []tabRow
	sel         int
	col         tabSection
	positions   [5]int
	after       *tabRow
	deleting    string   // d once: the loop or batch a second d deletes
	deleteNote  string   // what it is, or what happened, on the key line
	settings    bool     // , : the loop settings open once the board closes
	all         []tabRow // every card; rows is these, filtered to repo
	older       bool     // o: finished loops of any age are listed
	search      string   // /: words every shown card has
	searching   bool     // the search line is taking keys
	repo        string   // r: the repository the board shows, "" for all
	detail      bool
	vp          viewport.Model
	w, h        int
	contractors bool
	crew        []*contractor
	crewSel     int
	preview     *contractorView
	full        bool
	frame       int // the spinner's frame
	justDone    map[string]bool
	watcherText string
}

type tabTick struct{}

func tabTickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tabTick{} })
}

func newTabModel(act tabActions) tabModel {
	m := tabModel{motion: newSurfaceMotion(), act: act, vp: viewport.New(), w: 100, h: 30}
	m.load()
	m.selectCard()
	m.refreshCrew()
	m.watcherText = watcherLine(act.now())
	return m
}

func (m tabModel) Init() tea.Cmd { return tabTickCmd() }

func (m tabModel) current() (tabRow, bool) {
	if m.sel < 0 || m.sel >= len(m.rows) {
		return tabRow{}, false
	}
	if m.rows[m.sel].Section != m.col {
		return tabRow{}, false
	}
	return m.rows[m.sel], true
}

// actionable is the selected run when key ("a" approve, "s" stop) applies to it: approve only
// what needs you, stop only what is still live.
func (m tabModel) actionable(key string) (tabRow, bool) {
	r, ok := m.current()
	if !ok || r.RunID == "" {
		return tabRow{}, false
	}
	return r, key == "a" && r.Section == tabNeedsYou || key == "s" && r.Section != tabDone && r.Section != tabPlanned
}

func (m tabModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.editor != nil {
		return m.updateLoopEditor(msg)
	}
	if loaded, ok := msg.(tabLoopEditLoaded); ok {
		if loaded.err != nil {
			m.deleteNote = loaded.err.Error()
		} else {
			m.editor = newTabLoopEditor(loaded.view)
		}
		return m, nil
	}
	if m.full && m.preview != nil {
		if key, ok := msg.(tea.KeyPressMsg); ok {
			switch key.String() {
			case "esc":
				m.full = false
				m.refreshCrew()
				return m, nil
			case "q", "ctrl+c":
				return m, tea.Quit
			}
		}
		if _, ok := msg.(tabTick); ok {
			next, _ := m.preview.Update(contractorTick{})
			v := next.(contractorView)
			m.preview = &v
			return m, tabTickCmd()
		}
		if size, ok := msg.(tea.WindowSizeMsg); ok {
			m.w, m.h = size.Width, size.Height
		}
		next, cmd := m.preview.Update(msg)
		v := next.(contractorView)
		m.preview = &v
		if _, ok := msg.(tabSpin); ok {
			m.frame++
			return m, tabSpinCmd()
		}
		return m, cmd
	}
	if nm, cmd, ok := m.mouse(msg); ok {
		return nm, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.sizePreview()
		m.vp.SetWidth(m.w - 4)
		m.vp.SetHeight(max(m.h-6, 3))
	case tabTick:
		m.refreshCrew()
		// Keep the same row selected across a refresh, by its run (or planned step).
		cur, hadSelection := m.current()
		m.load()
		var counts [5]int
		found := false
		for _, r := range m.rows {
			if hadSelection && tabSameRow(r, cur) {
				m.col = r.Section
				m.positions[r.Section] = counts[r.Section]
				found = true
			}
			counts[r.Section]++
		}
		for sec, count := range counts {
			m.positions[sec] = min(m.positions[sec], max(0, count-1))
		}
		if !found {
			m.detail = false
		}
		m.selectCard()
		// Open details follow the run; SetContent keeps the scroll position.
		if r, ok := m.current(); ok && m.detail {
			m.vp.SetContent(m.detailText(r))
		}
		return m, tabTickCmd()
	case tabSpin:
		m.frame++
		return m, tabSpinCmd()
	case tea.KeyPressMsg:
		if m.searching && msg.String() != "ctrl+c" {
			return m.searchKey(msg.String(), msg.Text), nil
		}
		if !m.detail && (msg.String() == "tab" || msg.String() == "shift+tab") {
			m.contractors = !m.contractors
			if m.contractors {
				m.refreshCrew()
			}
			return m, nil
		}
		if m.contractors {
			return m.updateCrew(msg)
		}
		if m.detail {
			if msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
			switch msg.String() {
			case "esc", "q", "enter":
				m.detail = false
				return m, nil
			case "e":
				return m, m.openLoopEdit()
			case "c":
				m.continueCurrent()
				return m, nil
			case "a", "s":
				// The open card can be approved or stopped as on the board, without going back first.
				if r, ok := m.actionable(msg.String()); ok {
					m.after = &r
					return m, tea.Quit
				}
			}
			var cmd tea.Cmd
			m.vp, cmd = m.vp.Update(msg)
			return m, cmd
		}
		if msg.String() != "d" {
			m.deleting, m.deleteNote = "", ""
		}
		if msg.String() == "esc" && m.search != "" {
			return m.searchKey("esc", ""), nil
		}
		switch msg.String() {
		case "/":
			m.searching = true
		case "o":
			if m.act.allRows != nil {
				m.older = !m.older
				m.load()
				m.selectCard()
			}
		case "esc", "q", "ctrl+c":
			return m, tea.Quit
		case "left", "h":
			m.col = (m.col + 4) % 5
			m.selectCard()
		case "right", "l":
			m.col = (m.col + 1) % 5
			m.selectCard()
		case "up", "k":
			m.positions[m.col] = max(m.positions[m.col]-1, 0)
			m.selectCard()
		case "down", "j":
			m.positions[m.col]++
			m.selectCard()
		case "pgup":
			m.positions[m.col] = max(0, m.positions[m.col]-m.visibleCards())
			m.selectCard()
		case "pgdown":
			m.positions[m.col] += m.visibleCards()
			m.selectCard()
		case "home":
			m.positions[m.col] = 0
			m.selectCard()
		case "end":
			m.positions[m.col] = len(m.rows)
			m.selectCard()
		case "enter":
			if r, ok := m.current(); ok && r.Watch != "" {
				m.selectContractor(r.Watch)
				return m, nil
			}
			if r, ok := m.current(); ok {
				m.vp.SetContent(m.detailText(r))
				m.vp.GotoTop()
				m.detail = true
			}
		case "a", "s":
			if r, ok := m.actionable(msg.String()); ok {
				m.after = &r
				return m, tea.Quit
			}
		case "c":
			m.continueCurrent()
		case "e":
			return m, m.openLoopEdit()
		case ",":
			m.settings = true
			return m, tea.Quit
		case "r":
			m.repo = nextRepo(m.all, m.repo)
			m.load()
			m.sel, m.positions = -1, [5]int{}
			m.selectCard()
		case "d":
			return m.deleteKey(), nil
		}
	}
	return m, nil
}

// deleteID is the loop or batch d deletes for a card: its run, or a planned step's batch.
func deleteID(r tabRow) string {
	if r.RunID != "" {
		return r.RunID
	}
	if id, ok := strings.CutPrefix(r.Detail, "batch "); ok {
		return id
	}
	return ""
}

// deleteKey is d: the first arms it on the selected card and says what it deletes; a second on
// the same card deletes it.
func (m tabModel) deleteKey() tabModel {
	r, ok := m.current()
	if !ok || m.act.remove == nil || deleteID(r) == "" {
		return m
	}
	id := deleteID(r)
	if m.deleting != id {
		what := id
		if m.act.target != nil {
			if w, err := m.act.target(id); err == nil {
				what = w
			}
		}
		m.deleting, m.deleteNote = id, "d again deletes "+what+" for good · any other key keeps it"
		return m
	}
	m.deleting = ""
	if err := m.act.remove(id); err != nil {
		m.deleteNote = "not deleted: " + err.Error()
		return m
	}
	m.deleteNote = "deleted"
	m.load()
	m.selectCard()
	return m
}

func (m tabModel) View() tea.View {
	if m.editor != nil {
		return m.loopEditorView()
	}
	if m.full && m.preview != nil {
		return m.preview.View()
	}
	if m.contractors {
		return m.crewView()
	}
	if !m.detail {
		return m.jobsBoardView()
	}
	st := gateStyle{m.motion.theme()}
	w := max(m.w-4, 1)
	var b strings.Builder
	if !m.detail {
		b.WriteString(m.tabHeading(st) + "\n")
	}
	if m.detail {
		r, _ := m.current()
		keys := st.key("esc", "back") + "   " + st.key("↑↓", "scroll")
		if _, ok := m.actionable("a"); ok {
			keys += "   " + st.key("a", "approve")
		}
		if r, ok := m.current(); ok && r.RunID != "" {
			if run, err := loadLoopRun(r.RunID); err == nil && gateCanContinue(run) {
				keys += "   " + st.key("c", "continue")
			}
		}
		if _, ok := m.actionable("s"); ok {
			keys += "   " + st.key("s", "stop")
		}
		b.WriteString(st.heading(termSafe(r.Title), w) + "\n" + m.vp.View() + "\n\n" + keys)
	} else {
		welcome := ""
		if len(m.rows) == 0 {
			welcome = st.heading("Welcome to Partyline", w) + "\n" + st.key("ctrl-\\ o", "open the launcher") + "\n\n"
			b.WriteString(welcome)
		}
		keys := tabBoardKeys(st)
		if m.deleteNote != "" {
			keys = st.warn(m.deleteNote)
		}
		room := max(m.h-5-lipgloss.Height(keys)-strings.Count(welcome, "\n"), 1)
		b.WriteString(m.board(st, w, room) + "\n" + keys)
	}
	v := tea.NewView(lipgloss.NewStyle().Padding(1, 2).Render(lipgloss.NewStyle().Width(w).Render(b.String())))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion // cards, tabs and the wheel (loop_tab_mouse.go)
	v.BackgroundColor = lipgloss.Color(st.th.Surface)
	return v
}

// tabSameRow: a and b are the same card across a refresh. A planned step has no run, so its batch
// and step tell it apart from another step with the same title.
func tabSameRow(a, b tabRow) bool {
	if a.RunID != "" && b.RunID != "" {
		return a.RunID == b.RunID
	}
	return a.BatchID != "" && a.BatchID == b.BatchID && a.PlanStep > 0 && a.PlanStep == b.PlanStep
}

func (m tabModel) columnRows(sec tabSection) []int {
	var out []int
	for i, r := range m.rows {
		if r.Section == sec {
			out = append(out, i)
		}
	}
	return out
}

func (m *tabModel) selectCard() {
	in := m.columnRows(m.col)
	m.positions[m.col] = min(m.positions[m.col], max(len(in)-1, 0))
	m.sel = -1
	if len(in) > 0 {
		m.sel = in[m.positions[m.col]]
	}
}

func (m tabModel) visibleColumns() (int, int) {
	if m.w >= 110 {
		return 0, 5
	}
	return min(max(int(m.col)-1, 0), 2), 3
}

func (m tabModel) board(st gateStyle, w, h int) string {
	start, count := m.visibleColumns()
	cw := max((w-count+1)/count, 4)
	needs := len(m.columnRows(tabNeedsYou))
	header := st.text(ansix.Truncate(fmt.Sprintf("%d needs you · %d building · %d reviewing · %s", needs, len(m.columnRows(tabInProgress)), len(m.columnRows(tabInReview)), m.watcherText), max(w, 1), "…"))
	var columns []string
	for c := start; c < start+count; c++ {
		in := m.columnRows(tabSection(c))
		title := fmt.Sprintf("%s (%d)", strings.ToUpper(tabSectionNames[c]), len(in))
		colour := st.th.Muted
		if tabSection(c) == m.col {
			colour = st.th.Focus
		}
		heading := st.fg(colour).Bold(true).Render(title)
		var cards []string
		for _, i := range in {
			cards = append(cards, tabLine(st, m.rows[i], i == m.sel && tabSection(c) == m.col, cw, m.frame, tabCardMotion{m.motion, m.justDone}))
		}
		body := strings.Join(cards, "\n")
		lines := strings.Split(body, "\n")
		room := max(h-2, 1)
		offset := max((m.positions[c]+1)*(tabCardLines+2)-room, 0)
		offset = min(offset, max(len(lines)-room, 0))
		lines = lines[offset:min(offset+room, len(lines))]
		column := lipgloss.NewStyle().Width(cw).Height(room + 1).Render(heading + "\n" + strings.Join(lines, "\n"))
		columns = append(columns, column)
	}
	board := header + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, interleaveColumns(columns)...)
	if strips := tabBatchStrips(st, m.rows, w); len(strips) > 0 {
		board += "\n" + strings.Join(strips, "\n")
	}
	return board
}

func interleaveColumns(columns []string) []string {
	var out []string
	for i, c := range columns {
		if i > 0 {
			out = append(out, " ")
		}
		out = append(out, c)
	}
	return out
}

// tabCardLines is a card's content height: id and repo, the title on two lines, what is happening,
// and the state. The board scrolls by whole cards of this height plus the border.
const tabCardLines = 5

// tabLine draws a card: what the work is (its title, wrapped), where (the repository), what is
// happening now (the step and who is on it), and its state.
type tabCardMotion struct {
	surfaceMotion
	done map[string]bool
}

func tabLine(st gateStyle, r tabRow, selected bool, w int, frame int, extra ...tabCardMotion) string {
	glyph, colour := tabIndicatorGlyph(st.th, r, frame)
	var motion surfaceMotion
	var done map[string]bool
	if len(extra) > 0 {
		motion = extra[0].surfaceMotion
		done = extra[0].done
		state := "idle"
		switch {
		case rowAnimating(r):
			state = "working"
		case r.Section == tabNeedsYou || !r.Reset.IsZero() || r.State == loopPaused:
			state = "waiting"
		case r.State == loopPRReady:
			state = "done"
		case r.State == loopFailed:
			state = "failed"
		}
		glyph = motion.signal(state, 0)
	}
	id := r.RunID
	if id == "" {
		id = r.Detail // a planned step has no run yet: its batch ("batch 4cf83d")
	}
	inner := max(w-4, 1)
	clip := func(s string) string { return ansix.Truncate(termSafe(s), inner, "…") }
	head := st.fg(colour).Render(glyph+" "+id) + st.muted(" · "+r.Repo)
	if r.Repo == "" {
		head = st.fg(colour).Render(glyph + " " + id)
	}
	title := tabWrap(termSafe(r.Title), inner, 2)
	now := r.Batch
	if r.Section == tabPlanned {
		now = "" // the state line already says which step it is
	}
	// In review the state line already shows each reviewer; the detail would say it twice, so this
	// line says what is being reviewed instead.
	if len(r.Chips) > 0 {
		what := fmt.Sprintf("round %d review", r.Round)
		if r.State == loopBatchRev {
			what = "reviewers reading the briefs"
		}
		if now != "" {
			now += " · "
		}
		now += what
	}
	if r.Detail != "" && r.Section != tabDone && r.Section != tabPlanned && len(r.Chips) == 0 {
		if now != "" {
			now += " · "
		}
		now += r.Detail
	}
	content := ansix.Truncate(head, inner, "…") + "\n" + st.text(title[0]) + "\n" + st.text(title[1]) + "\n" + st.muted(clip(now)) + "\n" + tabStateLine(st, r, inner)
	border := st.th.Border
	if motion.settle > 0 && done[r.RunID] {
		border = st.th.Success
	}
	style := lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Width(w).Padding(0, 1)
	if selected {
		border = st.th.Focus
		style = style.Background(lipgloss.Color(st.th.Raised))
	}
	return style.BorderForeground(lipgloss.Color(border)).Render(content)
}

// tabGlyph is the state marker and its colour, from internal/theme.
func tabGlyph(th uitheme.Theme, r tabRow) (string, string) {
	var s uitheme.State
	switch {
	case r.Section == tabNeedsYou:
		s = uitheme.NeedsYou
	case r.Section == tabInReview, r.Section == tabInProgress:
		s = uitheme.Working
	case r.Section == tabPlanned:
		s = uitheme.Idle
	case r.State == loopPRReady:
		s = uitheme.Passed
	default:
		s = uitheme.Failed
	}
	return s.Glyph(), th.Colour(s)
}

// watcherLine says whether the watcher is running, from its heartbeat.
func watcherLine(now time.Time) string {
	s := loadWatcherState()
	if s.Heartbeat.IsZero() || now.Sub(s.Heartbeat) >= watcherStale {
		return "watcher not running"
	}
	return "watcher " + tabAge(now.Sub(s.Heartbeat))
}

// tabWrap breaks s into n lines of at most w cells, at spaces where it can, the last one ending in
// "…" when s is longer.
func tabWrap(s string, w, n int) []string {
	out := make([]string, n)
	words := strings.Fields(s)
	for i := 0; i < n && len(words) > 0; i++ {
		line := ""
		for len(words) > 0 {
			next := words[0]
			if line != "" {
				next = line + " " + words[0]
			}
			if ansix.StringWidth(next) > w && line != "" {
				break
			}
			line, words = next, words[1:]
		}
		if i == n-1 && len(words) > 0 {
			line += " " + strings.Join(words, " ")
		}
		out[i] = ansix.Truncate(line, w, "…")
	}
	return out
}

// detailText is a row's details wrapped to the popup, so a long goal or finding stays readable.
func (m tabModel) detailText(r tabRow) string {
	return lipgloss.NewStyle().Width(max(m.w-4, 20)).Render(m.act.detail(r))
}

// load reads the cards and keeps those in the chosen repository.
func (m *tabModel) load() {
	read := m.act.rows
	if m.older && m.act.allRows != nil {
		read = m.act.allRows
	}
	m.all = read(m.act.now())
	m.rows = m.all
	if m.repo == "" && m.search == "" {
		return
	}
	m.rows = nil
	for _, r := range m.all {
		if (m.repo == "" || r.Project == m.repo) && r.matchesSearch(m.search) {
			m.rows = append(m.rows, r)
		}
	}
}

// tabProjects is the repositories the cards are in, sorted.
func tabProjects(rows []tabRow) []string {
	var out []string
	for _, r := range rows {
		if r.Project != "" && !slices.Contains(out, r.Project) {
			out = append(out, r.Project)
		}
	}
	slices.Sort(out)
	return out
}

// nextRepo is the filter after cur: all repositories, then each in turn, then all again.
func nextRepo(rows []tabRow, cur string) string {
	ps := tabProjects(rows)
	i := -1
	if cur != "" {
		i = slices.Index(ps, cur)
	}
	if i+1 < len(ps) {
		return ps[i+1]
	}
	return ""
}

// continueCurrent is Continue on the selected card: a run holding for a model limit retries now,
// a paused run resumes. It needs no confirmation; a limit that still holds waits again.
func (m *tabModel) continueCurrent() {
	r, ok := m.current()
	if !ok || r.RunID == "" {
		return
	}
	run, err := loadLoopRun(r.RunID)
	if err != nil || !gateCanContinue(run) {
		m.deleteNote = "nothing to continue: this loop is not waiting on a limit or paused"
		return
	}
	if err := loopContinueRun(run.ID, "continued from the Loops tab"); err != nil {
		m.deleteNote = "continue failed: " + err.Error()
		return
	}
	m.deleteNote = "continuing " + termSafe(run.ID) + ": the review runs again now"
}
