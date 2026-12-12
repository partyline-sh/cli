package main

import (
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	uitheme "partyline.sh/partyline/internal/theme"
)

// fakeDispatch is the new-task box with a launcher that records what it was asked to start, a
// store that records what was kept, and the boundaries its folders are in.
type fakeDispatch struct {
	started []dispatchRequest
	known   map[string]dispatchKnown
	tree    map[string][]string // the folders of each folder; nil is fixTree
	recent  []string
	fail    error
	rows    []tmuxMenuItem
	kept    dispatchChoice // what load answers
	saved   []dispatchChoice
	saveErr error
	bounds  map[string]*dispatchBound
	listed  map[string][]string // the models each engine lists
}

// fixTree is the folders the fake's Folder menu reads.
var fixTree = map[string][]string{
	"/":              {"work"},
	"/work":          {"acme", "billing", "home", "notes"},
	"/work/home":     {".config", "Documents", "dev", "notes archive"},
	"/work/home/dev": {"acme-site", "café", "tools"},
	"/work/acme":     {".cache", "Website", "api", "web", "web-admin", "docs-web"},
	"/work/acme/web": {"src"},
	"/work/acme/api": {}, "/work/billing": {}, "/work/notes": {},
}

func (f *fakeDispatch) dirs(dir string) ([]string, bool, error) {
	tree := f.tree
	if tree == nil {
		tree = fixTree
	}
	names, ok := tree[dir]
	if !ok {
		return nil, false, &fs.PathError{Op: "open", Path: dir, Err: fs.ErrNotExist}
	}
	return names, false, nil
}

func (f *fakeDispatch) notDir(path string) string {
	if _, _, err := f.dirs(path); err != nil {
		if names, _, _ := f.dirs(filepath.Dir(path)); slices.Contains(names, filepath.Base(path)) {
			return ""
		}
		return "no such folder: " + dispatchTilde("/work/home", path)
	}
	return ""
}

func (f *fakeDispatch) acts() *menuDispatchActs {
	place := func(dir string) (string, bool) {
		branch, repo := map[string]string{"/work/acme/web": "main", "/work/acme/api": "feat/login", "/work/billing": "main", "/work/home/dev/tools": ""}[dir]
		return branch, repo
	}
	return &menuDispatchActs{
		engine:     func() string { return "claude" },
		engines:    func() []string { return []string{"claude", "codex", "gemini", "antigravity"} },
		home:       func() string { return "/work/home" },
		place:      place,
		bound:      func(dir string) *dispatchBound { return f.bounds[dir] },
		models:     func(engine string) []string { return f.listed[engine] },
		known:      func(engine string) dispatchKnown { return f.known[engine] },
		checkModel: checkSessionModel,
		userHome:   func() string { return "/work/home" },
		dirs:       f.dirs,
		mark:       place,
		notDir:     f.notDir,
		recent:     func() []string { return f.recent },
		refuse:     dispatchRefusal,
		start: func(req dispatchRequest) (string, error) {
			f.started = append(f.started, req)
			return "started claude in " + req.dir + "; the task is typed when its prompt is ready", f.fail
		},
		reload: func() []tmuxMenuItem { return f.rows },
		load:   func() dispatchChoice { return f.kept },
		save: func(c dispatchChoice, _ string) error {
			f.saved = append(f.saved, c)
			return f.saveErr
		},
	}
}

// dispatchMenu is the table fixture's menu with the new-task box, at w x h.
func dispatchMenu(t *testing.T, w, h int, rows ...int) (menuModel, *fakeDispatch, *menuCalls) {
	t.Helper()
	extra := 0
	if len(rows) > 0 {
		extra = rows[0]
	}
	f := &fakeDispatch{listed: map[string][]string{"claude": {"opus-4-8", "sonnet-5"}, "codex": {"acme/coder"}}}
	return dispatchMenuOn(t, f, w, h, extra)
}

func dispatchMenuOn(t *testing.T, f *fakeDispatch, w, h, extra int) (menuModel, *fakeDispatch, *menuCalls) {
	t.Helper()
	c := &menuCalls{}
	m := tableMenu(t, uitheme.Default(), extra, w, h)
	m.act = menuActions{
		focus:    func(id string) { c.focused = append(c.focused, id) },
		goBack:   func(id string) { c.focused = append(c.focused, id) },
		pick:     func(it tmuxMenuItem) error { c.picked = append(c.picked, it.label); return nil },
		dispatch: f.acts(),
	}
	nm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return nm.(menuModel), f, c
}

// runDispatchCmd runs the box's own command as the program would, and takes what it sends.
func runDispatchCmd(m menuModel, cmd tea.Cmd) menuModel {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			m = runDispatchCmd(m, c)
		}
	case dispatchDone, dispatchModels, dispatchFolderRows:
		nm, _ := m.Update(msg)
		return nm.(menuModel)
	}
	return m
}

// formPress presses keys with the form's commands run: the models listed, a folder menu, a start.
func formPress(m menuModel, keys ...string) menuModel {
	for _, k := range keys {
		var cmd tea.Cmd
		switch k {
		case "space":
			nm, c := m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			m, cmd = nm.(menuModel), c
		case "backspace":
			nm, c := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
			m, cmd = nm.(menuModel), c
		case "ctrl+u":
			nm, c := m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
			m, cmd = nm.(menuModel), c
		default:
			m, cmd = menuPress(m, k)
		}
		m = runDispatchCmd(m, cmd)
	}
	return m
}

func pressEnter(m menuModel) menuModel { return formPress(m, "enter") }

// chooseFolder types path into the Folder field, which has the cursor, and takes it with ⏎.
func chooseFolder(m menuModel, path string) menuModel {
	m = formPress(m, "enter", "ctrl+u")
	for _, r := range path {
		if r == ' ' {
			m = formPress(m, "space")
		} else {
			m = formPress(m, string(r))
		}
	}
	return formPress(m, "enter")
}

// typeModel takes the Model list's last row, which has the cursor's field, and types id there.
func typeModel(m menuModel, id string) menuModel {
	return formPress(typeText(formPress(m, "enter", "up", "enter"), id), "enter")
}
