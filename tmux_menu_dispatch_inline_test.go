package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// inlineMenu is the form's menu with models claude was used with, its aliases and recent folders.
func inlineMenu(t *testing.T, w, h int) (menuModel, *fakeDispatch) {
	t.Helper()
	f := &fakeDispatch{
		listed: map[string][]string{"claude": {"opus-4-8", "sonnet-5"}, "codex": {"acme/coder"}},
		known: map[string]dispatchKnown{"claude": {
			used:    []string{"sonnet-5", "claude-fable-5", "claude-opus-4-8", "acme/secure-large", "acme/secure-small", "acme/coder-mini", "acme/coder"},
			aliases: []string{"fable", "opus", "sonnet", "haiku"},
		}},
		recent: []string{"/work/home/dev/tools", "/work/acme/web"},
	}
	m, _, _ := dispatchMenuOn(t, f, w, h, 0)
	return formPress(m, menuDispatchKey), f
}

func keys(s string) []string { return strings.Split(s, "") }

// The lists and inputs that open under Model and Folder, at the sizes the form is kept at: they
// are part of the form, the form is never larger than the window, and a small window still shows
// three rows of a menu.
func TestDispatchInlineGolden(t *testing.T) {
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
		w, h := size[0], size[1]
		open := func() menuModel {
			m, _ := inlineMenu(t, w, h)
			return m
		}
		folder := func(typed string) menuModel {
			return formPress(formPress(open(), "down", "down", "down", "enter", "ctrl+u"), keys(typed)...)
		}
		for name, m := range map[string]menuModel{
			"modellist":   formPress(open(), "down", "down", "enter", "down", "down"),
			"modelother":  typeText(formPress(open(), "down", "down", "enter", "up", "enter"), "acme/coder-xl"),
			"foldertype":  formPress(folder("/work/acme/we"), "down"),
			"folderquick": folder(""),
			"folderbad":   formPress(folder("/work/nope/x"), "enter"),
		} {
			got := checkGolden(t, fmt.Sprintf("menu-dispatch-form-%s-%dx%d", name, w, h), m)
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != h {
				t.Errorf("%s %dx%d: %d rows", name, w, h, len(lines))
			}
			for _, line := range lines {
				if ansix.StringWidth(line) > w {
					t.Errorf("%s %dx%d: a row is %d wide", name, w, h, ansix.StringWidth(line))
				}
			}
			for _, want := range []string{"New session", "Task", "esc cancel", "╰─"} {
				if !strings.Contains(got, want) {
					t.Errorf("%s %dx%d: no %q", name, w, h, want)
				}
			}
			if rows := strings.Count(got, "○ ") + strings.Count(got, "● "); !strings.HasSuffix(name, "other") && name != "folderbad" && rows < 3 {
				t.Errorf("%s %dx%d: %d rows of the menu", name, w, h, rows)
			}
		}
	}
}

// The Model list: the default, what the engine listed, what it was used with, its aliases, each
// once, then other…; other… turns the field into an input that takes an id the launch would
// take and says why it does not take another; nothing typed there is a hotkey.
func TestDispatchModelList(t *testing.T) {
	m, _ := inlineMenu(t, 120, 38)
	m = formPress(m, "down", "down", "enter")
	want := []string{"", "opus-4-8", "sonnet-5", "claude-fable-5", "claude-opus-4-8", "acme/secure-large", "acme/secure-small", "acme/coder-mini", "acme/coder", "fable", "opus", "sonnet", "haiku", modelOther}
	if !slices.Equal(m.modelRows(), want) || !m.disp.form.models {
		t.Fatalf("the rows: %q", m.modelRows())
	}
	got := menuSnapshot(m)
	for _, want := range []string{"▸ ● default", "○ opus-4-8", "○ claude-fable-5  used before", "… 6 more", "↑↓ choose   ⏎ take it   esc back to the form"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q:\n%s", want, got)
		}
	}
	if m = formPress(m, "up"); !strings.Contains(menuSnapshot(m), "▸ ○ other…") || !strings.Contains(menuSnapshot(m), "○ haiku  alias") {
		t.Errorf("↑ from the first row is not other…:\n%s", menuSnapshot(m))
	}
	if got := formPress(m, "esc"); got.disp.form.inline() || got.disp.form.model != "" || !got.disp.focus {
		t.Errorf("esc in the list: %+v", got.disp.form)
	}
	if got := formPress(m, "up", "enter"); got.disp.form.model != "haiku" || got.disp.form.inline() {
		t.Errorf("an alias taken: %+v", got.disp.form)
	}
	// other…: typed text is text, on every key a hotkey has.
	closeRow := slices.IndexFunc(m.items, func(it tmuxMenuItem) bool { return it.key == "x" })
	m = formPress(m, "enter")
	sel := m.sel
	for _, k := range []string{"x", "Q", "n", "1", "s", "/", "d"} {
		m.armed = closeRow
		var cmd tea.Cmd
		if m, cmd = menuPress(m, k); cmd != nil || m.armed != -1 || m.sel != sel || m.tab != 0 || m.filtering || !m.disp.form.typing {
			t.Fatalf("%s did more than type a model id", k)
		}
	}
	if m.disp.form.typed != "xQn1s/d" || m.disp.draft != "" {
		t.Fatalf("typed %q, task %q", m.disp.form.typed, m.disp.draft)
	}
	m = formPress(formPress(m, "ctrl+u", "-", "x"), "enter")
	if got := menuSnapshot(m); !m.disp.form.typing || m.disp.form.model != "" || !strings.Contains(got, `"-x" is not a model id`) {
		t.Errorf("a refused id: %+v\n%s", m.disp.form, got)
	}
	nm, _ := m.Update(tea.PasteMsg{Content: "\x1b"})
	m = formPress(nm.(menuModel), "backspace", "backspace", "backspace")
	if m = formPress(typeText(m, "acme/coder-xl"), "enter"); m.disp.form.model != "acme/coder-xl" || m.disp.form.inline() || !strings.Contains(menuSnapshot(m), "‹ acme/coder-xl ›") {
		t.Errorf("a typed id: %+v", m.disp.form)
	}
	// It is in the list from then on, and esc from the input goes back to the list.
	if m = formPress(m, "enter"); !strings.Contains(menuSnapshot(m), "● acme/coder-xl  typed") {
		t.Errorf("the typed id is not listed:\n%s", menuSnapshot(m))
	}
	if m = formPress(m, "down", "enter", "esc"); !m.disp.form.models || m.disp.form.typing || m.modelRows()[m.disp.form.modelSel] != modelOther {
		t.Errorf("esc in the input: %+v", m.disp.form)
	}
}

// The models are asked for when the form opens and arrive later: the list says so until then,
// and its cursor stays on its row when they do.
func TestDispatchModelListLoads(t *testing.T) {
	f := &fakeDispatch{listed: map[string][]string{"claude": {"opus-4-8"}}, known: map[string]dispatchKnown{"claude": {used: []string{"acme/coder"}}}}
	m, _, _ := dispatchMenuOn(t, f, 120, 38, 0)
	m, cmd := menuPress(m, menuDispatchKey) // the form is open; nothing has answered
	m = formPress(m, "down", "down", "enter", "down")
	if got := menuSnapshot(m); !strings.Contains(got, "loading…") || !strings.Contains(got, "▸ ○ other…") || strings.Contains(got, "opus") {
		t.Fatalf("before the models arrive:\n%s", got)
	}
	m = runDispatchCmd(m, cmd)
	if got := menuSnapshot(m); strings.Contains(got, "loading…") || !strings.Contains(got, "▸ ○ other…") || !strings.Contains(got, "○ opus-4-8") || !strings.Contains(got, "○ acme/coder  used before") {
		t.Errorf("after they arrive:\n%s", got)
	}
}

// The Folder input: ⏎ opens it on the folder the form has, tab completes the highlighted folder
// and goes on into it, ← and ⌫ at a / go up, ⏎ takes a folder and refuses what is none, esc
// leaves the form as it was; no key typed there is a hotkey.
func TestDispatchFolderKeys(t *testing.T) {
	m, _ := inlineMenu(t, 120, 38)
	m = formPress(m, "down", "down", "down")
	labels := func(m menuModel) string {
		var out []string
		for _, r := range m.disp.form.folder.rows {
			out = append(out, r.label)
		}
		return strings.Join(out, ",")
	}
	in := func(m menuModel) string { return m.disp.form.folder.input }
	if m = formPress(m, "enter"); in(m) != "/work/acme/web" || labels(m) != "web,web-admin,Website,docs-web" || m.disp.form.folder.sel != 0 {
		t.Fatalf("opened on %q with %q", in(m), labels(m))
	}
	// Prefix matches whatever the case, then the names that only hold the text; no hidden folder.
	if m = formPress(formPress(m, "ctrl+u"), keys("/work/acme/WE")...); labels(m) != "web,web-admin,Website,docs-web" {
		t.Errorf("matches of WE: %q", labels(m))
	}
	if m = formPress(m, "down", "tab"); in(m) != "/work/acme/web-admin/" || m.disp.form.folder.sel != -1 {
		t.Errorf("tab on the second row: %q", in(m))
	}
	if m = formPress(m, "left"); in(m) != "/work/acme/" || labels(m) != "api,docs-web,web,web-admin,Website" {
		t.Errorf("← went to %q with %q", in(m), labels(m))
	}
	if got := formPress(m, "."); labels(got) != ".cache" {
		t.Errorf("a dot lists %q", labels(got))
	}
	// Descending: w, → takes web and lists what is in it; ⌫ at the / goes back up, twice.
	if m = formPress(m, "w", "right"); in(m) != "/work/acme/web/" || labels(m) != "src" {
		t.Errorf("→ into web: %q with %q", in(m), labels(m))
	}
	if m = formPress(m, "backspace", "backspace"); in(m) != "/work/" || labels(m) != "acme,billing,home,notes" {
		t.Errorf("⌫ twice: %q with %q", in(m), labels(m))
	}
	// A path ending in / is the folder itself; one that is none is refused, and stays.
	if got := formPress(m, "enter"); got.disp.form.dir != "/work" || got.disp.form.inline() {
		t.Errorf("⏎ on /work/: %+v", got.disp.form)
	}
	m = formPress(formPress(m, keys("nope/x")...), "enter")
	if got := menuSnapshot(m); !m.disp.form.folder.on || m.disp.form.dir != "" || !strings.Contains(got, "no such folder: /work/nope/x") || strings.Contains(got, "no folder matches") {
		t.Errorf("a path that is no folder:\n%s", got)
	}
	// Typing: every key a hotkey has is text, and a close armed with x is stood down.
	closeRow := slices.IndexFunc(m.items, func(it tmuxMenuItem) bool { return it.key == "x" })
	m = formPress(m, "ctrl+u")
	sel := m.sel
	for _, k := range []string{"x", "Q", "n", "1", "s", "d", "up", "down"} {
		m.armed = closeRow
		if m, _ = menuPress(m, k); m.armed != -1 || m.sel != sel || m.tab != 0 || m.filtering || !m.disp.form.folder.on || m.disp.form.field != wfFolder {
			t.Fatalf("%s did more than edit the folder", k)
		}
	}
	if in(m) != "xQn1sd" || m.disp.draft != "" {
		t.Errorf("typed %q, task %q", in(m), m.disp.draft)
	}
	// esc: the form has what it had.
	if m = formPress(m, "esc"); m.disp.form.inline() || m.disp.form.dir != "" || m.disp.form.at != "/work/acme/web" || !m.disp.focus {
		t.Errorf("esc: %+v", m.disp.form)
	}
	// ~, spaces and other alphabets: typed on the closed field, completed, taken.
	m = formPress(formPress(m, "enter", "ctrl+u"), "~", "/", "n", "tab")
	if in(m) != "~/notes archive/" {
		t.Fatalf("tab on a name with a space: %q", in(m))
	}
	if got := formPress(m, "enter"); got.disp.form.dir != "/work/home/notes archive" {
		t.Errorf("a folder with a space: %q", got.disp.form.dir)
	}
	m = formPress(formPress(m, "left", "d", "tab"), "c")
	if m = formPress(m, "enter"); m.disp.form.dir != "/work/home/dev/café" || !strings.Contains(menuSnapshot(m), "/work/home/dev/café") {
		t.Errorf("a folder in another alphabet: %q", m.disp.form.dir)
	}
	// A character typed on the closed field opens the input with it; a listing for text that has
	// since changed is dropped.
	m = formPress(m, "/")
	if in(m) != "~/dev/café/" || !m.disp.form.folder.on {
		t.Errorf("typing on the closed field: %q", in(m))
	}
	nm, _ := m.Update(dispatchFolderRows{seq: m.disp.form.folder.seq - 1, rows: []folderRow{{path: "/stale", label: "stale"}}})
	if labels(nm.(menuModel)) != "" {
		t.Error("a stale listing was shown")
	}
	// A name is drawn safe for the terminal.
	nm, _ = m.Update(dispatchFolderRows{seq: m.disp.form.folder.seq, rows: []folderRow{{path: "/x", label: "a\x1b[2Jb", branch: "m\x07n"}}})
	if got := nm.(menuModel).View().Content; strings.Contains(got, "\x1b[2J") || strings.Contains(got, "\x07") {
		t.Error("a folder's name reached the terminal raw")
	}
}

// With nothing typed the menu offers where a task is likely to go: the highlighted session's
// folder (the row that follows it again), the open sessions', the recent ones, then home's own.
func TestDispatchFolderQuickPicks(t *testing.T) {
	m, _ := inlineMenu(t, 120, 38)
	m = chooseFolder(formPress(m, "down", "down", "down"), "/work/acme/api")
	m = formPress(m, "enter", "ctrl+u")
	var got []string
	for _, r := range m.disp.form.folder.rows {
		got = append(got, r.label+"|"+r.tag)
	}
	want := []string{
		"follow highlighted session|/work/acme/web", "/work/acme/api|open session", "/work/acme/web|open session", "/work/notes|open session",
		"/work/a/folder/deep/enough/to/be/cut/short/here|open session", "~/dev/tools|recent", "~/dev|", "~/Documents|", "~/notes archive|",
	}
	if !slices.Equal(got, want) || m.disp.form.folder.sel != 0 {
		t.Fatalf("the quick picks:\n%s", strings.Join(got, "\n"))
	}
	if snap := menuSnapshot(m); !strings.Contains(snap, "▸ ○ follow highlighted session  /work/acme/web  ⎇ main") || !strings.Contains(snap, "● /work/acme/api/  ⎇ feat/login  open session") {
		t.Errorf("the menu:\n%s", snap)
	}
	if got := formPress(m, "enter"); got.disp.form.dir != "" || got.disp.form.at != "/work/acme/web" || got.disp.form.inline() {
		t.Errorf("follow highlighted session: %+v", got.disp.form)
	}
	if got := formPress(m, "up", "up", "tab"); got.disp.form.folder.input != "~/Documents/" {
		t.Errorf("tab on a quick pick: %q", got.disp.form.folder.input)
	}
	if got := formPress(m, "down", "down", "down", "enter"); got.disp.form.dir != "/work/notes" {
		t.Errorf("an open session's folder taken: %q", got.disp.form.dir)
	}
}

// The regression: ⏎ on Model and on Folder ran the new-session flow's own full-screen forms
// over the menu (tea.Exec). No key on any field of the form, with the menu's real actions, gives
// the program anything to run outside it; and the form's code names none of those forms.
func TestDispatchFormNeverLeavesTheMenu(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	listed := listSessionModels
	listSessionModels = func(string) []string { return nil }
	t.Cleanup(func() { listSessionModels = listed })
	base, f, _ := dispatchMenu(t, 120, 38)
	acts := menuDispatchActions()
	acts.start, acts.reload, acts.home = f.acts().start, f.acts().reload, func() string { return home }
	base.act.dispatch, base.disp = acts, menuDispatch{}
	var run func(m menuModel, cmd tea.Cmd, after string) menuModel
	run = func(m menuModel, cmd tea.Cmd, after string) menuModel {
		if cmd == nil {
			return m
		}
		msg := cmd()
		if kind := fmt.Sprintf("%T", msg); strings.Contains(strings.ToLower(kind), "exec") {
			t.Fatalf("%s gave the program a %s: something other than the menu would draw", after, kind)
		}
		switch msg := msg.(type) {
		case tea.BatchMsg:
			for _, c := range msg {
				m = run(m, c, after)
			}
		case dispatchModels, dispatchFolderRows, dispatchDone:
			nm, next := m.Update(msg)
			m = run(nm.(menuModel), next, after)
		}
		return m
	}
	press := func(m menuModel, k string) menuModel {
		var cmd tea.Cmd
		switch k {
		case "space":
			nm, c := m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			m, cmd = nm.(menuModel), c
		case "backspace":
			nm, c := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
			m, cmd = nm.(menuModel), c
		default:
			m, cmd = menuPress(m, k)
		}
		return run(m, cmd, k)
	}
	nm, cmd := menuPress(base, menuDispatchKey)
	open := run(nm, cmd, "opening the form")
	for field := range wfCount {
		for _, first := range []string{"enter", "space", "right", "left", "backspace", "a", "/", "~"} {
			m := open
			m.disp.form.field = field
			m = press(m, first)
			for _, k := range []string{"down", "up", "enter", "tab", "right", "left", "x", "enter", "esc", "enter", "enter"} {
				if !m.disp.focus {
					break // Start, Save or Cancel closed the form
				}
				m = press(m, k)
			}
		}
	}
	files, _ := filepath.Glob("tmux_menu_dispatch*.go")
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil || strings.HasSuffix(file, "_test.go") {
			continue
		}
		for _, banned := range []string{`tea\.Exec`, `\bpromptDir\(`, `\bpickSessionModel\(`, `\bPick\(`, `\bInput\(`, `\brunForm\(`} {
			if regexp.MustCompile(banned).Match(b) {
				t.Errorf("%s uses %s: the form draws everything itself", file, banned)
			}
		}
	}
}
