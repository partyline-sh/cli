package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	uitheme "partyline.sh/partyline/internal/theme"
)

// fakeDispatch is the task box with a launcher that records what it was asked to start.
type fakeDispatch struct {
	started []dispatchRequest
	picks   map[string]string // what each picker answers
	fail    error
	rows    []tmuxMenuItem
}

func (f *fakeDispatch) acts() *menuDispatchActs {
	pick := func(field string) tea.Cmd {
		return func() tea.Msg {
			v, ok := f.picks[field]
			return dispatchPicked{field: field, value: v, ok: ok}
		}
	}
	return &menuDispatchActs{
		engine: func() string { return "claude" },
		home:   func() string { return "/work/home" },
		branch: func(dir string) string {
			return map[string]string{"/work/acme/web": "main", "/work/acme/api": "feat/login"}[dir]
		},
		pickFolder: func(string) tea.Cmd { return pick("folder") },
		pickEngine: func() tea.Cmd { return pick("engine") },
		pickModel:  func(string) tea.Cmd { return pick("model") },
		refuse:     dispatchRefusal,
		start: func(req dispatchRequest) (string, error) {
			f.started = append(f.started, req)
			return "started claude in " + req.dir + "; the task is typed when its prompt is ready", f.fail
		},
		reload: func() []tmuxMenuItem { return f.rows },
	}
}

// dispatchMenu is the table fixture's menu with the task box, at w x h.
func dispatchMenu(t *testing.T, w, h int, rows ...int) (menuModel, *fakeDispatch, *menuCalls) {
	t.Helper()
	extra := 0
	if len(rows) > 0 {
		extra = rows[0]
	}
	f, c := &fakeDispatch{picks: map[string]string{}}, &menuCalls{}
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

// ctrlKey presses ctrl with a letter, and runs the box's own command as the program would.
func ctrlKey(m menuModel, r rune) menuModel {
	nm, cmd := m.Update(tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl})
	return runDispatchCmd(nm.(menuModel), cmd)
}

func runDispatchCmd(m menuModel, cmd tea.Cmd) menuModel {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case dispatchPicked, dispatchDone:
		nm, _ := m.Update(msg)
		return nm.(menuModel)
	}
	return m
}

func pressEnter(m menuModel) menuModel {
	nm, cmd := menuPress(m, "enter")
	return runDispatchCmd(nm, cmd)
}

// d puts the cursor in the box; every key typed there is the task's text and no hotkey fires;
// esc leaves the box with the task kept, and the hotkeys work again.
func TestDispatchBoxTakesEveryKeyWhileTyping(t *testing.T) {
	m, f, c := dispatchMenu(t, 120, 38)
	m, _ = menuPress(m, menuDispatchKey)
	if !m.disp.focus {
		t.Fatal("d did not put the cursor in the box")
	}
	task := "fix x and Q in 1/2 of the jobs, r=3 b s d"
	for _, r := range task {
		var cmd tea.Cmd
		k := string(r)
		if r == ' ' {
			nm, cc := m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			m, cmd = nm.(menuModel), cc
		} else {
			m, cmd = menuPress(m, k)
		}
		if cmd != nil {
			t.Fatalf("%q ran a command while typing", k)
		}
	}
	for _, k := range []string{"tab", "up", "down", "left", "right"} {
		before := m.sel
		var cmd tea.Cmd
		if m, cmd = menuPress(m, k); cmd != nil || m.sel != before || m.tab != 0 {
			t.Fatalf("%s acted while typing", k)
		}
	}
	if m.disp.draft != task || m.armed != -1 || m.filtering || m.renaming || m.after != nil || len(c.picked) != 0 || len(m.subOpen) != 0 {
		t.Fatalf("typing did more than type: draft %q armed %d filtering %v picked %v", m.disp.draft, m.armed, m.filtering, c.picked)
	}
	if !strings.Contains(menuSnapshot(m), "esc leave the box") {
		t.Errorf("the keys line does not say how to leave:\n%s", menuSnapshot(m))
	}
	nm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = nm.(menuModel)
	if m.disp.draft != task[:len(task)-1] {
		t.Errorf("backspace: %q", m.disp.draft)
	}
	nm, _ = m.Update(tea.PasteMsg{Content: "\npasted\x1b[2J"})
	if got := nm.(menuModel).disp.draft; !strings.HasSuffix(got, " pasted [2J") {
		t.Errorf("a paste kept a control character: %q", got)
	}
	m, cmd := menuPress(m, "esc")
	if cmd != nil || m.disp.focus || m.disp.draft == "" {
		t.Fatalf("esc: focus %v draft %q cmd %v", m.disp.focus, m.disp.draft, cmd != nil)
	}
	if m, _ = menuPress(m, "x"); m.armed < 0 {
		t.Error("x did not arm once the box was left")
	}
	if len(f.started) != 0 {
		t.Errorf("something was started: %v", f.started)
	}
}

// ⏎ starts a session on the task: in the highlighted session's folder, on the default engine and
// model, and in a new worktree when that is switched on. The launcher is given the task as it was
// typed; the row list is read again.
func TestDispatchStartsTheSessionAskedFor(t *testing.T) {
	m, f, _ := dispatchMenu(t, 120, 38)
	if m.disp.at != "/work/acme/web" || m.disp.branch != "main" || m.disp.engine != "claude" {
		t.Fatalf("the box does not follow the highlighted session: %+v", m.disp)
	}
	m, _ = menuPress(m, menuDispatchKey)
	if m = pressEnter(m); len(f.started) != 0 || !strings.Contains(m.note, "type a task first") {
		t.Fatalf("an empty task started something: %v %q", f.started, m.note)
	}
	m = typeText(m, "add login tests")
	f.rows = append([]tmuxMenuItem{{label: "claude", num: "9", paneID: "%9", dir: "/work/acme/web", engine: "claude"}}, m.items...)
	m = pressEnter(m)
	want := dispatchRequest{prompt: "add login tests", dir: "/work/acme/web", engine: "claude"}
	if len(f.started) != 1 || f.started[0] != want {
		t.Fatalf("started %+v, want %+v", f.started, want)
	}
	if m.disp.draft != "" || !m.disp.focus || m.disp.busy || !strings.HasPrefix(m.note, "✓ started claude") {
		t.Errorf("after the start: %+v note %q", m.disp, m.note)
	}
	if m.items[0].paneID != "%9" || m.items[m.sel].paneID != "%2" {
		t.Errorf("the rows were not read again with the selection kept: first %q selected %q", m.items[0].paneID, m.items[m.sel].paneID)
	}

	// ^W: in a new worktree. ^F, ^E and ^O: the flow's pickers. A model picked goes with the engine.
	f.picks = map[string]string{"folder": "/work/acme/api", "engine": "codex", "model": "acme/coder"}
	m = ctrlKey(ctrlKey(ctrlKey(ctrlKey(m, 'w'), 'f'), 'e'), 'o')
	m = pressEnter(typeText(m, "audit the token flow"))
	want = dispatchRequest{prompt: "audit the token flow", dir: "/work/acme/api", engine: "codex", model: "acme/coder", worktree: true}
	if len(f.started) != 2 || f.started[1] != want {
		t.Fatalf("started %+v, want %+v", f.started[len(f.started)-1], want)
	}
	if got := menuSnapshot(m); !strings.Contains(got, "codex · acme/coder · /work/acme/api ⎇ feat/login · in a new worktree") {
		t.Errorf("the box does not say where the next one starts:\n%s", got)
	}

	// An engine a task cannot be typed into is refused where it is picked, with the reason.
	f.picks["engine"] = "gemini"
	if m = ctrlKey(m, 'e'); m.disp.engine != "codex" || !strings.Contains(m.note, "a task cannot be typed into gemini") {
		t.Errorf("gemini was taken: engine %q note %q", m.disp.engine, m.note)
	}
	// A refused start says why and keeps the task.
	f.fail = fmt.Errorf("not starting \"codex\": the boundary /work/acme allows only the engine claude")
	m = pressEnter(typeText(m, "again"))
	if m.disp.draft != "again" || !strings.HasPrefix(m.note, "not started: not starting \"codex\"") {
		t.Errorf("a refusal: draft %q note %q", m.disp.draft, m.note)
	}
}

// The box takes three rows where every row fits above it, one row in a short window, and none in
// a window the list fills; no session row is given up for it, and the limits and notes stay.
func TestDispatchBoxGivesWayToTheRows(t *testing.T) {
	rows := func(got string) (n int) {
		for _, label := range []string{"1  acme api", "2  acme web", "3  notes", "4  a session who"} {
			n += strings.Count(strings.ReplaceAll(got, "   ", "  "), label)
		}
		return n
	}
	roomy, _, _ := dispatchMenu(t, 120, 38)
	if got := menuSnapshot(roomy); !strings.Contains(got, "╭─ new session · claude · default model · /work/acme/web ⎇ main") || !strings.Contains(got, "╰─ d type a task · ⏎ starts a session on it here") || rows(got) != 4 {
		t.Errorf("120x38:\n%s", got)
	}
	short, _, _ := dispatchMenu(t, 80, 24)
	got := menuSnapshot(short)
	if strings.Contains(got, "╭") || !strings.Contains(got, "d new task: a session starts on it") || rows(got) != 4 || strings.Contains(got, "more") {
		t.Errorf("80x24 keeps every row and shows one line for the box:\n%s", got)
	}
	for _, want := range []string{"LIMITS", "web page", "needs you", "37s · Running"} {
		if !strings.Contains(got, want) {
			t.Errorf("80x24 lost %q", want)
		}
	}
	// A list that fills the window: no row for the box, its key among the keys, the task typed there.
	full, _, _ := dispatchMenu(t, 80, 24, 12)
	if got := menuSnapshot(full); strings.Contains(got, "new task:") || strings.Contains(got, "╭") || !strings.Contains(got, "more") {
		t.Errorf("a full 80x24 gave the box a row:\n%s", got)
	}
	full, _ = menuPress(full, menuDispatchKey)
	full = typeText(full, "hello")
	if got := menuSnapshot(full); !strings.Contains(got, "❯ hello") {
		t.Errorf("a full 80x24: the task is not shown while it is typed:\n%s", got)
	}
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}, {80, 14}} {
		m, _, _ := dispatchMenu(t, size[0], size[1], size[1]%3)
		m, _ = menuPress(m, menuDispatchKey)
		m = typeText(m, strings.Repeat("a long task ", 20))
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != size[1] {
			t.Errorf("%dx%d: %d rows", size[0], size[1], len(lines))
		}
		for _, line := range lines {
			if w := ansix.StringWidth(line); w > size[0] {
				t.Errorf("%dx%d: a row is %d wide", size[0], size[1], w)
			}
		}
	}
}

// With no task box and nothing handed off, the menu is what it was: the same screen, the same
// keys (the existing goldens are drawn this way), and no mouse asked for.
func TestMenuUnchangedWithoutBoxOrSubagents(t *testing.T) {
	m := tableMenu(t, uitheme.Default(), 0, 120, 38)
	before := menuSnapshot(m)
	for _, k := range []string{menuDispatchKey, menuSubsKey} {
		nm, cmd := menuPress(m, k)
		if cmd != nil || menuSnapshot(nm) != before || nm.disp.focus || len(nm.subOpen) != 0 {
			t.Errorf("%s changed a menu with no box and no subagents", k)
		}
	}
	if m.View().MouseMode != tea.MouseModeNone {
		t.Error("the mouse was asked for with nothing to click")
	}
	right, _ := menuPress(m, "right")
	if right.items[right.sel].paneID != "%3" {
		t.Errorf("→ no longer moves down: on %q", right.items[right.sel].paneID)
	}
}

// A paste of any size leaves a task of at most dispatchPromptMax characters, says so, and the
// line drawn is the end of it.
func TestDispatchDraftIsCapped(t *testing.T) {
	m, _, _ := dispatchMenu(t, 120, 38)
	m, _ = menuPress(m, menuDispatchKey)
	nm, _ := m.Update(tea.PasteMsg{Content: strings.Repeat("word ", 4000) + "THE-END"})
	m = nm.(menuModel)
	if n := len([]rune(m.disp.draft)); n != dispatchPromptMax || !strings.Contains(m.note, "a task is limited to 2000 characters") {
		t.Fatalf("draft of %d characters, note %q", n, m.note)
	}
	if !strings.Contains(menuSnapshot(m), "a task is limited to 2000 characters") {
		t.Error("the limit is not said on the screen")
	}
	m = typeText(m, "more")
	if n := len([]rune(m.disp.draft)); n != dispatchPromptMax || !strings.Contains(m.note, "limited") {
		t.Errorf("typing past the limit: %d characters, note %q", n, m.note)
	}
	if got := widthTail("abc日本語def", 7); got != "本語def" {
		t.Errorf("the visible end: %q", got)
	}
	if got := widthTail("short", 80); got != "short" {
		t.Errorf("a line that fits: %q", got)
	}
}

// What is typed while a start is running is the next task: it is there when the start ends, and
// a start that is refused puts its own task back in front of it.
func TestDispatchKeepsTextTypedDuringAStart(t *testing.T) {
	for _, fail := range []bool{false, true} {
		m, f, _ := dispatchMenu(t, 120, 38)
		if fail {
			f.fail = fmt.Errorf("refused")
		}
		m, _ = menuPress(m, menuDispatchKey)
		m, start := menuPress(typeText(m, "first"), "enter")
		if !m.disp.busy || start == nil || !strings.Contains(menuSnapshot(m), "first  starting…") {
			t.Fatalf("the start is not shown running:\n%s", menuSnapshot(m))
		}
		m = runDispatchCmd(typeText(m, "next"), start)
		want := "next"
		if fail {
			want = "first next"
		}
		if m.disp.draft != want || m.disp.busy {
			t.Errorf("refused=%v: the box holds %q, want %q", fail, m.disp.draft, want)
		}
	}
}

// swapItems keeps a row's state and nothing the last scan named.
func TestSwapItemsCarriesNothingNamed(t *testing.T) {
	m, _ := subsMenu(t, 120, 38)
	fresh := append([]tmuxMenuItem{}, tableRows(0)...)
	for i := range fresh {
		fresh[i].status, fresh[i].activity, fresh[i].subs = "", "", nil
	}
	m = m.swapItems(append(fresh, tmuxCommandItems("ptln")...))
	for _, it := range m.items {
		if it.paneID != "%2" {
			continue
		}
		if it.status != "active" || it.activity != "" || len(it.subs) != 4 || it.subs[0].desc != "" {
			t.Errorf("status %q activity %q subs %+v", it.status, it.activity, it.subs)
		}
	}
}
