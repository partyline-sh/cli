package main

import (
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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
	// backlog is what the Backlog column's keys do (loop_tab_backlog.go); nil leaves them with no effect.
	backlog *tabBacklogActions
	// phone is ⇧P on the board (loop_tab_phone.go); nil leaves it with no effect.
	phone *tabPhoneActions
}

type tabModel struct {
	chrome      screenChrome
	editor      *tabLoopEditor
	entry       *tabBacklogEntry // n or e on the Backlog column: the title, then the idea, being typed
	autoOn      []string         // the shown repositories whose backlog starts its next item by itself
	motion      surfaceMotion
	act         tabActions
	rows        []tabRow
	sel         int
	col         tabSection
	positions   [tabSections]int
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
	phone       bool // the "loops" phone switch is on: the heading shows ☎ (loop_tab_phone.go)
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

func (m tabModel) Init() tea.Cmd { return tea.Batch(tabTickCmd(), m.chrome.load(screenLoops)) }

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
	// Before anything that returns early. The editor and a contractor's full view drop messages
	// they do not know; these two reschedule themselves, so dropping one stopped the header's
	// counts and the board's refresh until the window was reopened.
	switch msg.(type) {
	case screenChromeLoaded, screenChromeTick:
		cmd, _ := m.chrome.update(screenLoops, msg)
		return m, cmd
	case tabTick:
		if m.editor != nil {
			return m, tabTickCmd()
		}
	}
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
	// Everywhere but the search line (and the editor above, which returned): the board, an open
	// card, the Contractors tab and a contractor's full view take no text.
	if key, ok := msg.(tea.KeyPressMsg); ok && !m.searching && m.entry == nil {
		if quit, taken := m.chrome.switchKey(screenLoops, key.String()); taken {
			if quit {
				return m, tea.Quit
			}
			return m, nil
		}
		if cmd, taken := m.chrome.webKey(key.String()); taken {
			return m, cmd
		}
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
	case screenChromeLoaded, screenChromeTick:
		cmd, _ := m.chrome.update(screenLoops, msg)
		return m, cmd
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.sizePreview()
		m.vp.SetWidth(m.w - 4)
		m.vp.SetHeight(m.paneRoom(2)) // under the open card's title and its rule
	case tabTick:
		m.refreshCrew()
		// Keep the same row selected across a refresh, by its run (or planned step).
		cur, hadSelection := m.current()
		m.load()
		var counts [tabSections]int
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
		if m.entry != nil && msg.String() != "ctrl+c" {
			return m.entryKey(msg.String(), msg.Text), nil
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
		if msg.Text == menuPhoneKey {
			return m.togglePhone(), nil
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
			m.col = (m.col + tabSections - 1) % tabSections
			m.selectCard()
		case "right", "l":
			m.col = (m.col + 1) % tabSections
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
			if r, ok := m.current(); ok && r.Backlog != "" && msg.String() == "s" {
				m.startBacklogItem(r)
				return m, nil
			}
			if r, ok := m.actionable(msg.String()); ok {
				m.after = &r
				return m, tea.Quit
			}
		case "c":
			m.continueCurrent()
		case "n":
			m.newBacklogItem()
		case loopsBoardPageKey:
			m.openBoardPage()
		case "e":
			if r, ok := m.current(); ok && r.Backlog != "" {
				m.editBacklogItem(r)
				return m, nil
			}
			return m, m.openLoopEdit()
		case ",":
			m.settings = true
			return m, tea.Quit
		case "r":
			m.repo = nextRepo(m.all, m.repo)
			m.load()
			m.sel, m.positions = -1, [tabSections]int{}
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
	id, remove, target := deleteID(r), m.act.remove, m.act.target
	if r.Backlog != "" && m.act.backlog != nil {
		// A backlog item goes the way a loop does: d, then d again.
		id, remove, target = r.Backlog, m.act.backlog.remove, func(id string) (string, error) { return "backlog item " + termSafe(id), nil }
	}
	if !ok || remove == nil || id == "" {
		return m
	}
	if m.deleting != id {
		what := id
		if target != nil {
			if w, err := target(id); err == nil {
				what = w
			}
		}
		m.deleting, m.deleteNote = id, "d again deletes "+what+" for good · any other key keeps it"
		return m
	}
	m.deleting = ""
	if err := remove(id); err != nil {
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
	return m.detailView()
}

// detailView is an open card: its title, its rounds and findings in the viewport, and the keys
// that apply to it.
func (m tabModel) detailView() tea.View {
	st := gateStyle{m.motion.theme()}
	r, _ := m.current()
	keys := "↑↓ scroll"
	if _, ok := m.actionable("a"); ok {
		keys += " · a approve"
	}
	if r.RunID != "" {
		if run, err := loadLoopRun(r.RunID); err == nil && gateCanContinue(run) {
			keys += " · c continue"
		}
	}
	if _, ok := m.actionable("s"); ok {
		keys += " · s stop"
	}
	j := m.jobsFrame(screenKeys{esc: "back"}, true)
	v := j.screenView(strings.Split(st.heading(termSafe(r.Title), max(m.w-4, 1)), "\n"), strings.Split(m.vp.View(), "\n"), []string{keys})
	v.MouseMode = tea.MouseModeCellMotion // the wheel scrolls the details (loop_tab_mouse.go)
	return v
}

// jobsFrame is Jobs' frame drawing for Loops: the shared header with Loops showing, and the shared
// keys this view has. Its h is the room the frame leaves, as Jobs' views count it.
func (m tabModel) jobsFrame(keys screenKeys, switching bool) jobsTabModel {
	j := jobsTabModel{theme: m.motion.theme(), chrome: m.chrome}.sized(m.w, m.h)
	j.host = &screenHost{id: screenLoops, needs: loopsNeedingYou(m.all), keys: keys, switching: switching}
	return j
}

// paneRoom is the rows a Loops view has for its content under a heading of `heading` rows: the
// window less the shared header, the heading (and the blank row under it), the rule, one row of
// keys and the shared keys.
func (m tabModel) paneRoom(heading int) int {
	return max(m.h-screenChromeTop(m.h)-heading-m.headingRows()+1-3, 1)
}

// tabSameRow: a and b are the same card across a refresh. A planned step has no run, so its batch
// and step tell it apart from another step with the same title.
func tabSameRow(a, b tabRow) bool {
	if a.RunID != "" && b.RunID != "" {
		return a.RunID == b.RunID
	}
	if a.Backlog != "" || b.Backlog != "" {
		return a.Backlog == b.Backlog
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
		return 0, tabSections
	}
	return min(max(int(m.col)-1, 0), tabSections-3), 3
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

// tabGlyph is the state marker and its colour, from internal/theme.
func tabGlyph(th uitheme.Theme, r tabRow) (string, string) {
	var s uitheme.State
	switch {
	case r.Section == tabNeedsYou:
		s = uitheme.NeedsYou
	case r.Section == tabInReview, r.Section == tabInProgress:
		s = uitheme.Working
	case r.Section == tabPlanned, r.Section == tabBacklog:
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
	return "watcher running"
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
	m.autoOn = nil
	if m.act.backlog != nil && m.act.backlog.auto != nil {
		m.autoOn = m.act.backlog.auto(m.repo)
	}
	m.loadPhone()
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
