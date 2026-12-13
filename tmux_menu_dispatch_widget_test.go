package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// tab and shift-tab go through every field; ↑ and ↓ take the buttons as one row, and ←/→ move
// between them; ←/→ cycle the engines a task can be typed into and the models the engine lists,
// the default first; a new engine starts on its default model.
func TestDispatchFormFields(t *testing.T) {
	m, _, _ := dispatchMenu(t, 120, 38)
	m = formPress(m, menuDispatchKey)
	field := func(keys ...string) int {
		m = formPress(m, keys...)
		return m.disp.form.field
	}
	for want := 1; want <= wfCount; want++ {
		if got := field("tab"); got != want%wfCount {
			t.Fatalf("tab %d: on field %d", want, got)
		}
	}
	if field("shift+tab") != wfCancel || field("shift+tab") != wfSave || field("up") != wfWorktree || field("down") != wfStart {
		t.Errorf("shift-tab, ↑ and ↓ around the buttons end on field %d", m.disp.form.field)
	}
	if field("left") != wfStart || field("right") != wfSave || field("right", "right") != wfCancel || field("down") != wfTask || field("up") != wfStart {
		t.Errorf("←/→ on the buttons, and ↓/↑ past them, end on field %d", m.disp.form.field)
	}
	m = formPress(m, "up", "up", "up") // Model
	var models []string
	for range 3 {
		models = append(models, m.disp.form.model)
		m = formPress(m, "right")
	}
	if strings.Join(models, ",") != ",opus-4-8,sonnet-5" || m.disp.form.model != "" {
		t.Errorf("→ on Model went through %q", models)
	}
	if m = formPress(m, "left"); m.disp.form.model != "sonnet-5" || !strings.Contains(menuSnapshot(m), "‹ sonnet 5 ›") {
		t.Errorf("← on Model: %q\n%s", m.disp.form.model, menuSnapshot(m))
	}
	if m = formPress(m, "up", "left"); m.disp.form.engine != "codex" || m.disp.form.model != "" {
		t.Errorf("← on Engine: %+v", m.disp.form.dispatchChoice)
	}
	if m = formPress(m, "right", "right"); m.disp.form.engine != "codex" {
		t.Errorf("→ twice did not come back round to codex: %q", m.disp.form.engine)
	}
	// Worktree: space switches it in a repository's folder.
	if m = formPress(m, "down", "down", "down", "space"); !m.disp.form.worktree || !strings.Contains(menuSnapshot(m), "[x] start in a new worktree") {
		t.Errorf("space did not switch the worktree on:\n%s", menuSnapshot(m))
	}
	// A folder that is not a repository: the switch is off, with the reason, and stays off.
	m, _, _ = dispatchMenu(t, 120, 38)
	m, _ = menuPress(m, "down") // the notes session, in no repository
	m = formPress(m, menuDispatchKey, "down", "down", "down", "down", "space")
	if got := menuSnapshot(m); m.disp.form.worktree || !strings.Contains(got, "[ ] new worktree   not a git repository") || !strings.Contains(m.note, "a new worktree needs a git repository, and /work/notes is not in one") {
		t.Errorf("the worktree switch outside a repository: note %q\n%s", m.note, got)
	}
	// A folder chosen in the form is kept over the highlighted session's; the menu's first row
	// follows it again.
	if m = chooseFolder(formPress(m, "up"), "/work/acme/api"); m.disp.form.at != "/work/acme/api" || m.disp.form.branch != "feat/login" || !m.disp.form.repo || !m.disp.focus || m.disp.form.dir != "/work/acme/api" {
		t.Errorf("the folder chosen: %+v", m.disp.form.dispatchPlace)
	}
	if m = formPress(m, "enter", "ctrl+u", "enter"); m.disp.form.dir != "" || m.disp.form.at != "/work/notes" || !strings.Contains(menuSnapshot(m), "/work/notes   the highlighted session's") {
		t.Errorf("follow highlighted session: %+v", m.disp.form.dispatchPlace)
	}
	// esc in the input: the form is still open, on what it had.
	if m = formPress(m, "enter", "ctrl+u", "/", "w", "esc"); !m.disp.focus || m.disp.form.at != "/work/notes" || m.disp.form.inline() {
		t.Errorf("a cancelled input: open %v at %q", m.disp.focus, m.disp.form.at)
	}
}

// Save keeps the form's choice, in this menu and for the next, and the box names it; Cancel and
// esc close the form with the choice as it was and the task kept.
func TestDispatchFormSaveAndCancel(t *testing.T) {
	m, f, _ := dispatchMenu(t, 120, 38)
	edit := func(m menuModel) menuModel {
		return formPress(typeText(formPress(m, menuDispatchKey), "a task"), "down", "right", "down", "right", "down", "down", "space")
	}
	was := m.disp.dispatchChoice
	for name, leave := range map[string][]string{"esc": {"esc"}, "Cancel": {"down", "right", "right", "enter"}} {
		if got := formPress(edit(m), leave...); got.disp.focus || got.disp.dispatchChoice != was || got.disp.draft != "a task" || len(f.saved) != 0 {
			t.Errorf("%s: open %v choice %+v draft %q kept %v", name, got.disp.focus, got.disp.dispatchChoice, got.disp.draft, f.saved)
		}
	}
	m = formPress(edit(m), "down", "right", "enter")
	want := dispatchChoice{engine: "codex", model: "acme/coder", worktree: true}
	if m.disp.focus || m.disp.dispatchChoice != want || len(f.saved) != 1 || f.saved[0] != want || m.disp.draft != "a task" || len(f.started) != 0 {
		t.Fatalf("Save: open %v choice %+v kept %v started %v", m.disp.focus, m.disp.dispatchChoice, f.saved, f.started)
	}
	if got := menuSnapshot(m); !strings.Contains(got, "new session · codex · acme/coder · /work/acme/web ⎇ main · new worktree") || !strings.Contains(got, "✓ kept for the next task") {
		t.Errorf("the box after Save:\n%s", got)
	}
	// The next form opens on it, and the box follows the selection with it.
	if again := formPress(m, menuDispatchKey); again.disp.form.dispatchChoice != want {
		t.Errorf("the form reopened on %+v", again.disp.form.dispatchChoice)
	}
	if moved, _ := menuPress(m, "down"); !strings.Contains(menuSnapshot(moved), "new session · codex · acme/coder · /work/notes ─") {
		t.Errorf("a worktree is named for a folder in no repository:\n%s", menuSnapshot(moved))
	}
	f.saveErr = errors.New("disk full")
	if m = formPress(m, menuDispatchKey, "down", "right", "up", "up", "right", "enter"); m.disp.engine != "claude" || !strings.Contains(m.note, "kept for this menu only: disk full") {
		t.Errorf("a choice that could not be kept: engine %q note %q", m.disp.engine, m.note)
	}
}

// What was kept is read by the next menu: the file round trip, and what is dropped on the way in.
func TestDispatchChoiceRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if got := loadDispatchChoice(); got != (dispatchChoice{}) {
		t.Fatalf("nothing kept reads as %+v", got)
	}
	dir := t.TempDir()
	want := dispatchChoice{engine: "codex", model: "acme/coder", dir: dir, worktree: true}
	if err := saveDispatchChoice(want, ""); err != nil {
		t.Fatal(err)
	}
	if got := loadDispatchChoice(); got != want {
		t.Errorf("read back %+v, want %+v", got, want)
	}
	if fi, err := os.Stat(dispatchChoicePath()); err != nil || fi.Mode().Perm() != 0o600 || !strings.HasPrefix(dispatchChoicePath(), os.Getenv("HOME")) {
		t.Errorf("the file: %v %v at %s", fi, err, dispatchChoicePath())
	}
	// A menu opened after it starts on what was kept.
	f := &fakeDispatch{}
	m, _, _ := dispatchMenuOn(t, f, 120, 38, 0)
	if m.disp.dispatchChoice != (dispatchChoice{engine: "claude"}) {
		t.Fatalf("the fixture kept something: %+v", m.disp.dispatchChoice)
	}
	_ = saveDispatchChoice(want, "") // the fixture moved HOME: kept again, where the next menu reads
	acts := f.acts()
	acts.load = loadDispatchChoice
	fresh := newMenuModel(tableRows(0), "%2", menuActions{focus: func(string) {}, dispatch: acts})
	nm, _ := fresh.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
	if got := nm.(menuModel).disp; got.dispatchChoice != want || got.at != dir {
		t.Errorf("the next menu starts on %+v at %q", got.dispatchChoice, got.at)
	}
	// An engine a task cannot be typed into, a model that is no id and a folder that is gone.
	_ = saveDispatchChoice(dispatchChoice{engine: "gemini", model: "x", dir: filepath.Join(dir, "gone")}, "")
	if got := loadDispatchChoice(); got != (dispatchChoice{}) {
		t.Errorf("a stale choice was read as %+v", got)
	}
	_ = saveDispatchChoice(dispatchChoice{engine: "claude", model: "-x", dir: "relative"}, "")
	if got := loadDispatchChoice(); got != (dispatchChoice{engine: "claude"}) {
		t.Errorf("a bad model or folder was read as %+v", got)
	}
	_ = os.WriteFile(dispatchChoicePath(), []byte("{not json"), 0o600)
	if got := loadDispatchChoice(); got != (dispatchChoice{}) {
		t.Errorf("a broken file was read as %+v", got)
	}
}

// Start goes through the menu's own launch function with what the form holds: the session
// `ptln new` builds, opened by the launcher, with the task left for its pane.
func TestDispatchFormStartsThroughTheLaunchFunction(t *testing.T) {
	m, _, _ := dispatchMenu(t, 120, 38)
	launcher := withFakeLauncher(t)
	dir := t.TempDir()
	m.act.dispatch.start = menuDispatchStart
	m.act.dispatch.dirs, m.act.dispatch.notDir = dispatchListDirs, dispatchNotDir
	m = typeText(formPress(m, menuDispatchKey), "add login tests")
	m = formPress(chooseFolder(formPress(m, "down", "right", "down", "right", "down"), dir), "down", "down", "enter")
	if len(launcher.opened) != 1 {
		t.Fatalf("opened %d sessions, note %q", len(launcher.opened), m.note)
	}
	sp := launcher.opened[0]
	if sp.Dir != dir || sp.Argv[0] != "codex" || sp.LaunchModel != "acme/coder" || strings.Contains(strings.Join(sp.Argv, " "), "login") {
		t.Errorf("the session: %+v", sp)
	}
	if left := launcher.left["%42"]; left.Prompt != "add login tests" || left.PID != 4242 {
		t.Errorf("the task left for the pane: %+v", left)
	}
	if m.disp.focus || !strings.HasPrefix(m.note, "✓ started codex") {
		t.Errorf("after the start: open %v note %q", m.disp.focus, m.note)
	}
}

// Clicks on the form, where the menu already has the mouse: a field takes the cursor, a line of
// the engine list is taken, a button is pressed, and the list behind does nothing. A menu that
// has not asked for the mouse takes no click at all.
func TestDispatchFormClicks(t *testing.T) {
	m, f := subsMenu(t, 120, 38)
	find := func(m menuModel, text string) (x, y int) {
		for y, line := range strings.Split(menuSnapshot(m), "\n") {
			if i := strings.Index(line, text); i >= 0 {
				return len([]rune(line[:i])), y
			}
		}
		t.Fatalf("no %q on the screen:\n%s", text, menuSnapshot(m))
		return 0, 0
	}
	click := func(m menuModel, text string, dx int) menuModel {
		x, y := find(m, text)
		nm, cmd := m.Update(tea.MouseClickMsg{X: x + dx, Y: y, Button: tea.MouseLeft})
		return runDispatchCmd(nm.(menuModel), cmd)
	}
	if m = click(m, "a task for a new session", 2); !m.disp.focus || m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatal("a click on the box did not open the form")
	}
	sel := m.sel
	if m = click(m, "Worktree", 0); m.disp.form.field != wfWorktree || m.disp.form.worktree {
		t.Errorf("a click on Worktree: field %d on %v", m.disp.form.field, m.disp.form.worktree)
	}
	if m = click(m, "LIMITS", 0); m.sel != sel || !m.disp.focus || m.disp.form.field != wfWorktree {
		t.Error("a click on the list behind the form did something")
	}
	m = formPress(click(m, "Engine", 0), "enter")
	if m = click(m, "○ codex", 0); m.disp.form.engine != "codex" || m.disp.form.list {
		t.Errorf("a click on the list's codex: %+v", m.disp.form)
	}
	if m = click(m, "[ Save settings ]", 3); m.disp.focus || len(f.saved) != 1 || f.saved[0].engine != "codex" {
		t.Errorf("a click on Save: open %v kept %v", m.disp.focus, f.saved)
	}
	m = typeText(formPress(m, menuDispatchKey), "a task")
	if m = click(m, "[ Start session ]", 0); m.disp.focus || len(f.started) != 1 || f.started[0].engine != "codex" {
		t.Errorf("a click on Start: open %v started %v", m.disp.focus, f.started)
	}
	if m = click(formPress(m, menuDispatchKey), "[ Cancel ]", 9); m.disp.focus {
		t.Error("a click on Cancel left the form open")
	}
	plain, f, _ := dispatchMenu(t, 120, 38)
	plain = formPress(plain, menuDispatchKey)
	if plain = click(plain, "[ Save settings ]", 3); !plain.disp.focus || len(f.saved) != 0 {
		t.Error("a menu that has not asked for the mouse took a click")
	}
}
