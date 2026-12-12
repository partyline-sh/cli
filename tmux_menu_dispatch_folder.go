package main

import (
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The Folder field as an input with a menu of folders under it. ⏎ or a typed character on the
// field opens it on the folder the form has; the menu lists the folders that complete what is
// typed, or, with nothing typed, where a task is likely to go. The folders are read in a command
// (tmux_menu_dispatch_dirs.go), never in a key press or while painting; a listing that arrives
// for text since changed is dropped (seq).

// folderEdit is the open input.
type folderEdit struct {
	on    bool
	input string // as typed: ~ is the home folder
	rows  []folderRow
	sel   int    // the highlighted row, -1 when ⏎ takes the typed path itself
	note  string // what the listing left out, or why it could not be read
	seq   int
	wait  bool // a listing has been asked for and has not arrived
}

// folderRow is one line of the menu.
type folderRow struct {
	path, label, tag string
	branch           string
	repo             bool
	follow           bool // not a folder: the highlighted session's, whichever that is
}

// folderQuery is what a listing is asked for.
type folderQuery struct {
	input, home, follow string
	open                []string // the folders of the open sessions
}

type dispatchFolderRows struct {
	seq  int
	rows []folderRow
	note string
}

// folderAsk asks for the menu for the input as it now stands.
func (m menuModel) folderAsk() (menuModel, tea.Cmd) {
	d := m.act.dispatch
	e := &m.disp.form.folder
	e.seq++
	e.wait, e.sel = true, -1
	m.disp.form.why = ""
	q := folderQuery{input: e.input, home: d.userHome()}
	for _, it := range m.items {
		if it.paneID != "" && it.dir != "" && !slices.Contains(q.open, it.dir) {
			q.open = append(q.open, it.dir)
		}
	}
	if m.sessionSel >= 0 && m.sessionSel < len(m.items) && m.items[m.sessionSel].paneID != "" {
		q.follow = m.items[m.sessionSel].dir
	}
	if q.follow == "" {
		q.follow = d.home()
	}
	seq := e.seq
	return m, func() tea.Msg {
		rows, note := dispatchFolderMenu(d, q)
		return dispatchFolderRows{seq: seq, rows: rows, note: note}
	}
}

// widgetFolderField is a key on the Folder field while it is closed: ⏎ opens the input, and so
// does anything typed, which then goes into it.
func (m menuModel) widgetFolderField(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := k.String()
	typed := k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && k.Text != "" && key != "space"
	if key != "enter" && key != "space" && key != "backspace" && !typed {
		return m, nil
	}
	f := &m.disp.form
	f.closeInline()
	f.folder = folderEdit{on: true, input: dispatchTilde(m.act.dispatch.userHome(), f.at), sel: -1}
	if key == "enter" || key == "space" {
		return m.folderAsk()
	}
	return m.widgetFolderKey(k)
}

// folderType adds typed or pasted text to the input.
func (m menuModel) folderType(text string) (tea.Model, tea.Cmd) {
	e := &m.disp.form.folder
	if len([]rune(e.input))+len([]rune(text)) > 4096 { // PATH_MAX and then some
		return m, nil
	}
	e.input += text
	return m.folderAsk()
}

// widgetFolderKey is a key in the open input.
func (m menuModel) widgetFolderKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := &m.disp.form
	e := &f.folder
	n := len(e.rows)
	switch key := k.String(); key {
	case "esc":
		f.closeInline()
	case "enter":
		return m.folderTake(), nil
	case "up", "shift+tab":
		if n > 0 {
			e.sel = (max(e.sel, 0) + n - 1) % n
		}
	case "down":
		if n > 0 {
			e.sel = (e.sel + 1) % n
		}
	case "tab", "right":
		if n == 0 {
			return m, nil
		}
		// The highlighted folder becomes the path, with a / to go on into it.
		e.input = strings.TrimSuffix(dispatchTilde(m.act.dispatch.userHome(), e.rows[max(e.sel, 0)].path), "/") + "/"
		return m.folderAsk()
	case "left":
		e.input = folderUp(e.input)
		return m.folderAsk()
	case "backspace":
		if strings.HasSuffix(e.input, "/") {
			e.input = folderUp(e.input)
		} else if r := []rune(e.input); len(r) > 0 {
			e.input = string(r[:len(r)-1])
		}
		return m.folderAsk()
	case "ctrl+u":
		e.input = ""
		return m.folderAsk()
	default:
		if k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && k.Text != "" {
			return m.folderType(dispatchText(k.Text))
		}
	}
	return m, nil
}

// folderUp is the path one level up, ending in its /: ~/a/b/ and ~/a/b give ~/a/, and the top
// level gives the empty input, where the menu offers the usual places.
func folderUp(input string) string {
	p := strings.TrimSuffix(input, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 && p != "~" {
		return p[:i+1]
	}
	return ""
}

// folderTake is ⏎: the highlighted row, or the typed path when none is. A path that is no folder
// stays in the input, with the reason under it.
func (m menuModel) folderTake() menuModel {
	d := m.act.dispatch
	f := &m.disp.form
	e := f.folder
	path := ""
	switch {
	case e.sel >= 0 && e.sel < len(e.rows) && e.rows[e.sel].follow:
		f.dir = "" // dispatchSync follows the highlighted session again
		f.closeInline()
		return m
	case e.sel >= 0 && e.sel < len(e.rows):
		path = e.rows[e.sel].path
	case strings.TrimSpace(e.input) == "":
		f.why = "type a folder, or choose one below"
		return m
	default:
		path = folderExpand(d.userHome(), e.input)
	}
	if why := d.notDir(path); why != "" {
		f.why = why
		return m
	}
	f.dir = path // dispatchSync reads the place and its boundary
	f.closeInline()
	return m
}

// folderExpand is the typed path as a folder: ~ is home, and a path that starts at neither ~
// nor / is under home.
func folderExpand(home, input string) string {
	switch {
	case input == "~" || strings.HasPrefix(input, "~/"):
		return filepath.Join(home, strings.TrimPrefix(input, "~"))
	case filepath.IsAbs(input):
		return filepath.Clean(input)
	}
	return filepath.Join(home, input)
}

// dispatchTilde is path with home written as ~.
func dispatchTilde(home, path string) string {
	if home != "" && home != "/" && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}
