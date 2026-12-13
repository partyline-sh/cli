package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	uitheme "partyline.sh/partyline/internal/theme"
)

// d opens the form; every key typed there is the task's text and no hotkey fires; a close armed
// with x is stood down; esc closes the form with the task kept, and the hotkeys work again.
func TestDispatchFormTakesEveryKey(t *testing.T) {
	m, f, c := dispatchMenu(t, 120, 38)
	closeRow := slices.IndexFunc(m.items, func(it tmuxMenuItem) bool { return it.key == "x" })
	m.armed = closeRow // x was pressed once
	m = formPress(m, menuDispatchKey)
	if !m.disp.focus || m.armed != -1 {
		t.Fatalf("d did not open the form and stand the close down: open %v armed %d", m.disp.focus, m.armed)
	}
	m.armed = closeRow
	if m, cmd := menuPress(m, "x"); cmd != nil || m.armed != -1 || m.disp.draft != "x" {
		t.Fatalf("x in the form closed a session: armed %d draft %q", m.armed, m.disp.draft)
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
	// On every field: the list behind the form does not move, and no hotkey fires.
	for field := range wfCount {
		for _, k := range []string{"x", "Q", "n", "1", "s", "/", "up", "down"} {
			m.disp.form.field = field
			m.disp.form.closeInline() // a key on Folder opens its input: each key starts on the field
			before := m.sel
			if m, _ = menuPress(m, k); !m.disp.focus || m.sel != before || m.tab != 0 || m.armed != -1 || m.after != nil || m.filtering {
				t.Fatalf("%s acted on the list from field %d", k, field)
			}
		}
	}
	if m.renaming || len(c.picked) != 0 || len(m.subOpen) != 0 {
		t.Fatalf("the keys did more than type: picked %v", c.picked)
	}
	m.disp.form.field = wfTask
	if m = formPress(m, "ctrl+u"); m.disp.draft != "" {
		t.Error("ctrl-u did not clear the task")
	}
	m = typeText(m, task)
	if got := menuSnapshot(m); !strings.Contains(got, "esc cancel") || strings.Contains(got, "switch screen") {
		t.Errorf("the keys line does not say how to leave, or offers a screen switch:\n%s", got)
	}
	m = formPress(m, "backspace")
	if m.disp.draft != task[:len(task)-1] {
		t.Errorf("backspace: %q", m.disp.draft)
	}
	nm, _ := m.Update(tea.PasteMsg{Content: "\npasted\x1b[2J"})
	if got := nm.(menuModel).disp.draft; !strings.HasSuffix(got, " pasted [2J") {
		t.Errorf("a paste kept a control character: %q", got)
	}
	m, cmd := menuPress(m, "esc")
	if cmd != nil || m.disp.focus || m.disp.draft == "" {
		t.Fatalf("esc: open %v draft %q cmd %v", m.disp.focus, m.disp.draft, cmd != nil)
	}
	if !strings.Contains(menuSnapshot(m), "❯ "+task[:20]) {
		t.Errorf("the box does not show the task that was kept:\n%s", menuSnapshot(m))
	}
	if m, _ = menuPress(m, "x"); m.armed < 0 {
		t.Error("x did not arm once the form was closed")
	}
	if len(f.started) != 0 || len(f.saved) != 0 {
		t.Errorf("something was started or kept: %v %v", f.started, f.saved)
	}
}

// ⏎ in the task starts a session on it: in the highlighted session's folder, on the default
// engine and model, and with what the form's fields were set to. The launcher is given the task
// as it was typed; the row list is read again; the form closes and the box names the choice.
func TestDispatchStartsTheSessionAskedFor(t *testing.T) {
	m, f, _ := dispatchMenu(t, 120, 38)
	if m.disp.at != "/work/acme/web" || m.disp.branch != "main" || m.disp.engine != "claude" {
		t.Fatalf("the box does not follow the highlighted session: %+v", m.disp)
	}
	m = formPress(m, menuDispatchKey)
	if m = pressEnter(m); len(f.started) != 0 || !strings.Contains(m.note, "type a task first") || !m.disp.focus {
		t.Fatalf("an empty task started something: %v %q", f.started, m.note)
	}
	m = typeText(m, "add login tests")
	f.rows = append([]tmuxMenuItem{{label: "claude", num: "9", paneID: "%9", dir: "/work/acme/web", engine: "claude"}}, m.items...)
	m = pressEnter(m)
	want := dispatchRequest{prompt: "add login tests", dir: "/work/acme/web", engine: "claude"}
	if len(f.started) != 1 || f.started[0] != want {
		t.Fatalf("started %+v, want %+v", f.started, want)
	}
	if m.disp.draft != "" || m.disp.focus || m.disp.busy || !strings.HasPrefix(m.note, "✓ started claude") {
		t.Errorf("after the start: %+v note %q", m.disp, m.note)
	}
	if m.items[0].paneID != "%9" || m.items[m.sel].paneID != "%2" {
		t.Errorf("the rows were not read again with the selection kept: first %q selected %q", m.items[0].paneID, m.items[m.sel].paneID)
	}

	// The fields: → on Engine, a model id typed from the Model list's last row, a folder typed
	// in the Folder input, space on Worktree, then the Start button. The model goes with the engine.
	m = formPress(m, menuDispatchKey)
	m = typeText(m, "audit the token flow")
	m = typeModel(formPress(m, "down", "right", "down"), "acme/coder-large")
	m = formPress(chooseFolder(formPress(m, "down"), "/work/acme/api"), "down", "space", "down", "enter")
	want = dispatchRequest{prompt: "audit the token flow", dir: "/work/acme/api", engine: "codex", model: "acme/coder-large", worktree: true}
	if len(f.started) != 2 || f.started[1] != want {
		t.Fatalf("started %+v, want %+v", f.started[len(f.started)-1], want)
	}
	kept := dispatchChoice{engine: "codex", model: "acme/coder-large", dir: "/work/acme/api", worktree: true}
	if len(f.saved) != 2 || f.saved[1] != kept || m.disp.dispatchChoice != kept {
		t.Errorf("what was last used is not kept: %+v", f.saved)
	}
	if got := menuSnapshot(m); !strings.Contains(got, "new session · codex · acme/coder-large · /work/acme/api ⎇ feat/login · new worktree") || !strings.Contains(got, "╰─ d new task") {
		t.Errorf("the box does not say where the next one starts:\n%s", got)
	}

	// An engine a task cannot be typed into is listed with the reason and cannot be taken.
	m = formPress(m, menuDispatchKey, "down", "enter", "down")
	if got := menuSnapshot(m); !strings.Contains(got, "▸ ○ gemini       no way to hand it a first message") || !strings.Contains(got, "● codex") {
		t.Errorf("the engine list:\n%s", got)
	}
	if m = formPress(m, "enter"); m.disp.form.engine != "codex" || !m.disp.form.list || !strings.Contains(m.note, "a task cannot be handed to gemini: gemini's help lists --prompt-interactive") {
		t.Errorf("gemini was taken: engine %q note %q", m.disp.form.engine, m.note)
	}
	if m = formPress(m, "up", "up", "enter"); m.disp.form.engine != "claude" || m.disp.form.list || m.disp.form.model != "" {
		t.Errorf("claude was not taken from the list: %+v", m.disp.form)
	}
	// A refused start says why and keeps the task.
	f.fail = fmt.Errorf("not starting \"claude\": the boundary /work/acme allows only the engine codex")
	m = pressEnter(typeText(formPress(m, "up"), "again"))
	if m.disp.draft != "again" || !strings.HasPrefix(m.note, "not started: not starting \"claude\"") {
		t.Errorf("a refusal: draft %q note %q", m.disp.draft, m.note)
	}
}

// The box takes three rows where every row fits above it, one row in a short window, and none in
// a window the list fills; no session row is given up for it, and the limits and notes stay. The
// form is never wider or taller than the window, and a window with no room for it takes the task
// on the hint line.
func TestDispatchBoxGivesWayToTheRows(t *testing.T) {
	rows := func(got string) (n int) {
		for _, label := range []string{"1  acme api", "2  acme web", "3  notes", "4  a session who"} {
			n += strings.Count(strings.ReplaceAll(got, "   ", "  "), label)
		}
		return n
	}
	roomy, _, _ := dispatchMenu(t, 120, 38)
	if got := menuSnapshot(roomy); !strings.Contains(got, "╭─ new session · claude · default model · /work/acme/web ⎇ main") || !strings.Contains(got, "╰─ d new task ─") || rows(got) != 4 || strings.Contains(got, "^") {
		t.Errorf("120x38:\n%s", got)
	}
	short, _, _ := dispatchMenu(t, 80, 24)
	got := menuSnapshot(short)
	if strings.Contains(got, "╭") || !strings.Contains(got, "d new task · claude · default model · /work/acme/web") || rows(got) != 4 || strings.Contains(got, "more") {
		t.Errorf("80x24 keeps every row and shows one line for the box:\n%s", got)
	}
	for _, want := range []string{"LIMITS", "web page", "needs you", "37s · Running"} {
		if !strings.Contains(got, want) {
			t.Errorf("80x24 lost %q", want)
		}
	}
	// A list that fills the window: no row for the box, its key among the keys, and the form opens.
	full, _, _ := dispatchMenu(t, 80, 24, 12)
	if got := menuSnapshot(full); strings.Contains(got, "new task ·") || strings.Contains(got, "╭") || !strings.Contains(got, "more") {
		t.Errorf("a full 80x24 gave the box a row:\n%s", got)
	}
	full = typeText(formPress(full, menuDispatchKey), "hello")
	if got := menuSnapshot(full); !strings.Contains(got, "Task      hello▏") || !strings.Contains(got, "[ Start session ]") {
		t.Errorf("a full 80x24: the form is not drawn:\n%s", got)
	}
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}, {80, 14}, {44, 11}, {80, 10}, {40, 8}} {
		m, f, _ := dispatchMenu(t, size[0], size[1], size[1]%3)
		m = typeText(formPress(m, menuDispatchKey), strings.Repeat("a long task ", 20))
		steps := [][]string{nil, {"down", "enter", "down"}, {"esc", "tab", "tab", "tab", "tab"}}
		if size[1] <= 10 {
			steps = steps[:1]
		}
		for _, keys := range steps {
			m = formPress(m, keys...)
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != size[1] {
				t.Errorf("%dx%d: %d rows", size[0], size[1], len(lines))
			}
			for _, line := range lines {
				if w := ansix.StringWidth(line); w > size[0] {
					t.Errorf("%dx%d: a row is %d wide", size[0], size[1], w)
				}
			}
			if got := menuSnapshot(m); size[1] > 10 && !strings.Contains(got, "Engine") {
				t.Errorf("%dx%d: the form is not drawn:\n%s", size[0], size[1], got)
			}
		}
		if size[1] > 10 {
			continue
		}
		// No room for the form: the task alone, on the hint line, and ⏎ starts it.
		m = formPress(m, "tab", "down", "left") // nothing to move to
		if got := menuSnapshot(m); strings.Contains(got, "Engine") || !strings.Contains(got, "a long task ▏") || m.disp.form.field != wfTask {
			t.Errorf("%dx%d: the task is not on the hint line:\n%s", size[0], size[1], got)
		}
		if m = pressEnter(m); len(f.started) != 1 || m.disp.focus {
			t.Errorf("%dx%d: ⏎ did not start the task: %v", size[0], size[1], f.started)
		}
	}
	for _, size := range [][2]int{{30, 6}, {20, 5}, {10, 3}, {1, 1}} { // nothing to read, and no crash
		m, _, _ := dispatchMenu(t, size[0], size[1])
		_ = typeText(formPress(m, menuDispatchKey), "x").View()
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
	m = formPress(m, menuDispatchKey)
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
	// A paste goes to the task only while the cursor is on it.
	nm, _ = formPress(m, "ctrl+u", "down").Update(tea.PasteMsg{Content: "pasted"})
	if got := nm.(menuModel).disp.draft; got != "" {
		t.Errorf("a paste on the Engine field typed %q", got)
	}
	if got := widthTail("abc日本語def", 7); got != "本語def" {
		t.Errorf("the visible end: %q", got)
	}
	if got := widthTail("short", 80); got != "short" {
		t.Errorf("a line that fits: %q", got)
	}
}

// A start closes the form and the box shows it running. What is typed in the form while it runs
// is the next task: it is there when the start ends, and a start that is refused puts its own
// task back in front of it. A second start waits for the first.
func TestDispatchKeepsTextTypedDuringAStart(t *testing.T) {
	for _, fail := range []bool{false, true} {
		m, f, _ := dispatchMenu(t, 120, 38)
		if fail {
			f.fail = fmt.Errorf("refused")
		}
		m = formPress(m, menuDispatchKey)
		m, start := menuPress(typeText(m, "first"), "enter")
		if !m.disp.busy || m.disp.focus || start == nil || !strings.Contains(menuSnapshot(m), "first  starting…") {
			t.Fatalf("the start is not shown running:\n%s", menuSnapshot(m))
		}
		m = typeText(formPress(m, menuDispatchKey), "next")
		if again := pressEnter(m); len(f.started) != 0 || !strings.Contains(again.note, "still starting") || again.disp.draft != "next" {
			t.Errorf("a second start did not wait: %v %q", f.started, again.note)
		}
		m = runDispatchCmd(m, start)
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
