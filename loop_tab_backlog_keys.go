package main

import "strings"

// The Backlog column's keys: n new, e edit, s start, b the board on the local page, which is where
// the order is set. ⏎ and d are the board's own.

// loopsBoardPageKey opens the web page on the board (boardPageOpen). The ctrl-\ menu's key for the
// page is ⇧W (menuWebPageKey); b here lands on the board rather than on usage.
const loopsBoardPageKey = "b"

// backlogKeys is the key line while the Backlog column is the one you are in.
func backlogKeys(older string) []string {
	return []string{"←→ columns", "↑↓ cards", "pgup/pgdn page", "⏎ open", "n new", "e edit", "s start", "d delete", loopsBoardPageKey + " web page", older, "r repo", "tab contractors", ", settings", tabPhoneHint}
}

// tabBacklogEntry is an item being typed on the key line: its title, then an idea's text.
type tabBacklogEntry struct {
	id          string // the item e edits; "" for a new one
	title, text string
	onText      bool // the title is entered; the idea's text is being typed
	hasText     bool // an idea: a brief's or a batch's text is not typed here
	// A new item when the board's filter does not name one repository: its folder is asked first.
	askRepo bool
	repo    string
	wrong   string // why the folder typed was not taken
}

func (e tabBacklogEntry) line() string {
	what := "New backlog item"
	if e.id != "" {
		what = "Edit " + termSafe(e.id)
	}
	switch {
	case e.askRepo:
		return what + " · repository folder: " + termSafe(e.repo) + "▏  " + termSafe(strings.TrimSuffix(e.wrong+" · ", " · ")) + "enter, then the title · esc cancels"
	case e.onText:
		return what + " · idea: " + termSafe(e.text) + "▏  enter saves · esc cancels"
	case e.hasText:
		return what + " · title: " + termSafe(e.title) + "▏  enter, then the idea · esc cancels"
	}
	return what + " · title: " + termSafe(e.title) + "▏  enter saves · esc cancels"
}

// newBacklogItem is n on the Backlog column: a title, then the idea.
func (m *tabModel) newBacklogItem() {
	if m.col == tabBacklog && m.act.backlog != nil {
		m.entry = &tabBacklogEntry{hasText: true}
		if m.act.backlog.place != nil {
			m.entry.askRepo = m.act.backlog.place(m.repo, "") != nil // not one repository: ask, do not guess
		}
	}
}

// editBacklogItem is e on a backlog card: its title, and an idea's text. A brief is replaced with
// `ptln loop backlog edit <id> --brief <file>`.
func (m *tabModel) editBacklogItem(r tabRow) {
	if m.act.backlog == nil {
		return
	}
	it, err := m.act.backlog.get(r.Backlog)
	if err != nil {
		m.deleteNote = err.Error()
		return
	}
	m.entry = &tabBacklogEntry{id: it.ID, title: it.Title, text: it.Idea, hasText: it.Kind == backlogIdea}
}

// startBacklogItem is s on a backlog card: its loop starts as `ptln loop backlog start` starts it,
// and the key line says what happened. A start that fails leaves the card with the reason.
func (m *tabModel) startBacklogItem(r tabRow) {
	if m.act.backlog == nil || m.act.backlog.start == nil {
		return
	}
	said, err := m.act.backlog.start(r.Backlog)
	m.deleteNote = termSafe(said)
	if err != nil {
		m.deleteNote = "not started: " + termSafe(err.Error())
	}
	m.load()
	m.selectCard()
}

// openBoardPage is b: the local page, on the board, in the browser.
func (m *tabModel) openBoardPage() {
	if m.act.backlog == nil || m.act.backlog.page == nil {
		return
	}
	m.deleteNote = "opening the board in your browser; backlog order is set there"
	if err := m.act.backlog.page(); err != nil {
		m.deleteNote = "the page was not opened: " + termSafe(err.Error())
	}
}

// entryKey takes a key while an item is being typed.
func (m tabModel) entryKey(key, text string) tabModel {
	e := m.entry
	field := &e.title
	switch {
	case e.askRepo:
		field = &e.repo
	case e.onText:
		field = &e.text
	}
	switch key {
	case "esc":
		m.entry = nil
	case "backspace":
		if r := []rune(*field); len(r) > 0 {
			*field = string(r[:len(r)-1])
		}
	case "ctrl+u":
		*field = ""
	case "enter":
		if e.askRepo {
			if err := m.act.backlog.place("", e.repo); strings.TrimSpace(e.repo) == "" || err != nil {
				e.wrong = "not a repository"
				return m
			}
			e.askRepo = false
			return m
		}
		if strings.TrimSpace(e.title) == "" {
			return m // an item needs a title
		}
		if e.hasText && !e.onText {
			e.onText = true
			return m
		}
		m.entry = nil
		var err error
		if e.id == "" {
			err = m.act.backlog.add(m.repo, e.repo, strings.TrimSpace(e.title), e.text)
		} else {
			err = m.act.backlog.edit(e.id, strings.TrimSpace(e.title), e.text)
		}
		m.deleteNote = "saved to the backlog"
		if err != nil {
			m.deleteNote = "not saved: " + err.Error()
		}
		m.load()
		m.selectCard()
	default:
		*field += text
	}
	return m
}
