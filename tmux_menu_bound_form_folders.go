package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The boundary form's Folders: the folders it holds (x marks one to be taken out on Save, x again
// keeps it) and a row to type a folder to add, where tab completes it. On Save the rules are saved
// first; then a folder marked is taken out (`boundary rm`), and a folder typed is shown with what
// its joining restarts and closes (the confirmation B shows) before it is added. With no folder
// typed and the rules changed, what restarts to apply them is shown the same way (⇧R's
// confirmation). Nothing restarts or closes without that second ⏎.

// boundFolderDone is a completion of the folder being typed, read off the key path.
type boundFolderDone struct {
	input string // what it completes
	to    string // the completed text
	cands []string
}

func (boundFolderDone) boundMsg() {}

// formFolderRows is the form's Folders rows: one per folder held, then the row to add one.
func (f boundForm) formFolderRows() []boundFormRow {
	var rows []boundFormRow
	if f.edit != nil {
		for _, fo := range f.edit.Folders {
			rows = append(rows, boundFormRow{kind: "folder", value: fo.Path})
		}
	}
	return append(rows, boundFormRow{kind: "addfolder"})
}

// folderKey takes a key on a Folders row; taken false hands it to the rest of the form.
func (m menuModel) folderKey(k tea.KeyPressMsg, r boundFormRow) (menuModel, tea.Cmd, bool) {
	f := &m.bui.form
	switch r.kind {
	case "folder":
		if k.Text != "x" {
			return m, nil, false
		}
		if i := slices.Index(f.drop, r.value); i >= 0 {
			f.drop = slices.Delete(f.drop, i, i+1)
		} else {
			f.drop = append(f.drop, r.value)
		}
		return m, nil, true
	case "addfolder":
		switch k.String() {
		case "tab":
			input := f.folder
			return m, func() tea.Msg {
				to, cands := completeFolder(input)
				return boundFolderDone{input: input, to: to, cands: cands}
			}, true
		case "backspace":
			if r := []rune(f.folder); len(r) > 0 {
				f.folder = string(r[:len(r)-1])
			}
			f.cands = nil
			return m, nil, true
		case "enter":
			if strings.TrimSpace(f.folder) == "" {
				return m, nil, true
			}
			path := typedFolder(strings.TrimSpace(f.folder))
			if st, err := os.Stat(path); err != nil || !st.IsDir() {
				m.bui.note = tildeHome(path) + " is not a folder"
				return m, nil, true
			}
			f.add, f.folder, f.cands = filepath.Clean(path), "", nil
			if f.edit == nil && !f.nameEdited {
				f.name = boundaryFolderName(m.act.bound.groups(), f.add)
			}
			f.sel++
			return m, nil, true
		}
		if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && len([]rune(f.folder)) < 400 {
			f.folder += k.Text
			f.cands = nil
			return m, nil, true
		}
	}
	return m, nil, false
}

// foldersAfterSave takes out the folders marked and shows what adding the folder typed, or
// applying the changed rules, restarts and closes. ok false: nothing of the kind to do.
func (m menuModel) foldersAfterSave(f boundForm, name string, rulesChanged bool) (menuModel, bool) {
	gi := slices.IndexFunc(m.bui.groups, func(g boundaryGroup) bool { return strings.EqualFold(g.Name, name) })
	if gi < 0 {
		return m, false
	}
	var notes []string
	for _, path := range f.drop {
		out, err := m.act.bound.rmFolder(path)
		if err != nil && out == "" {
			notes = append(notes, firstLineOf(err.Error()))
		} else {
			notes = append(notes, firstLineOf(out))
		}
	}
	if len(f.drop) > 0 {
		m.bui.groups = m.act.bound.groups()
		if gi = slices.IndexFunc(m.bui.groups, func(g boundaryGroup) bool { return strings.EqualFold(g.Name, name) }); gi < 0 {
			return m.closeBound(strings.Join(notes, ". ")), true
		}
	}
	g := m.bui.groups[gi]
	home := m.bui.home
	switch {
	case f.add != "":
		m.bui = menuBoundUI{groups: m.bui.groups, home: home, screen: bsConfirm, group: g.key(), plan: m.act.bound.planFolder(f.add, g, m.items), note: strings.Join(notes, ". ")}
		m.keys.arm()
		return m, true
	case rulesChanged:
		if p := boundaryRestartPlan(g, m.items); slices.ContainsFunc(p.steps, func(s boundStep) bool { return s.kind == stepRestart || s.kind == stepClose }) {
			m.bui = menuBoundUI{groups: m.bui.groups, home: home, group: g.key()}
			m = m.openRestart(g, bsNone)
			m.bui.note = strings.Join(notes, ". ")
			return m, true
		}
	}
	if len(notes) > 0 {
		return m.closeBound(strings.Join(notes, ". ")), true
	}
	return m, false
}

// saveNote is what the Save row says Save will do besides saving the rules.
func (m menuModel) saveNote(f boundForm) string {
	var parts []string
	if len(f.drop) > 0 {
		var paths []string
		for _, p := range f.drop {
			paths = append(paths, tildeHome(p))
		}
		parts = append(parts, "takes "+strings.Join(paths, ", ")+" out")
	}
	if f.add != "" {
		parts = append(parts, "shows what adding "+tildeHome(f.add)+" restarts and closes")
	} else if f.edit != nil {
		next := f.ruleGroup()
		if next.rulesHash() != f.edit.tidy().rulesHash() {
			var tabs []string
			for _, it := range hereRows(m.items, *f.edit) {
				tabs = append(tabs, it.num+" "+strings.TrimSpace(it.label))
			}
			if len(tabs) > 0 {
				parts = append(parts, "shows what restarts to apply it: "+strings.Join(tabs, ", "))
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "saving " + strings.Join(parts, "; ")
}
