package main

import (
	"fmt"
	"strings"
	"testing"

	ansix "github.com/charmbracelet/x/ansi"
)

// finance is the boundary the fixture's /work/billing is in: claude and opencode, the models
// acme/secure-*, starting on acme/secure-large.
func finance() *dispatchBound {
	g := fixGroups()[0]
	return &dispatchBound{title: g.title(), rules: g.rules(g.Folders[0])}
}

// boundaryForm is the form with /work/billing chosen as its folder.
func boundaryForm(t *testing.T, w, h int) (menuModel, *fakeDispatch) {
	t.Helper()
	f := &fakeDispatch{
		bounds: map[string]*dispatchBound{fixFolder: finance()},
		listed: map[string][]string{"claude": {"opus-4-8", "acme/secure-small"}, "codex": {"acme/coder"}},
	}
	m, _, _ := dispatchMenuOn(t, f, w, h, 0)
	return chooseFolder(formPress(m, menuDispatchKey, "down", "down", "down"), fixFolder), f
}

// The form at the sizes the menu's other screens are kept at: as it opens, with the cursor on a
// field, with the engine list open, in a folder that is no repository, and in a boundary's folder.
func TestDispatchFormGolden(t *testing.T) {
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
		w, h := size[0], size[1]
		open := func() menuModel {
			m, _, _ := dispatchMenu(t, w, h)
			return formPress(m, menuDispatchKey)
		}
		plain, _, _ := dispatchMenu(t, w, h)
		notes, _ := menuPress(plain, "down")
		bound, _ := boundaryForm(t, w, h)
		for name, m := range map[string]menuModel{
			"open":       open(),
			"model":      formPress(open(), "down", "down", "right"),
			"engines":    formPress(open(), "down", "enter", "down"),
			"norepo":     formPress(notes, menuDispatchKey, "down", "down", "down", "down"),
			"boundary":   bound,
			"boundlist":  formPress(bound, "up", "up", "enter", "down"),
			"savebutton": formPress(typeText(open(), "add tests for the login handler"), "up", "right"),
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
			for _, want := range []string{"New session", "Task", "Engine", "esc cancel"} {
				if !strings.Contains(got, want) {
					t.Errorf("%s %dx%d: no %q", name, w, h, want)
				}
			}
		}
	}
}

// In a boundary's folder the form offers only what the boundary allows, as its own new-session
// screen does: its engines (one that cannot take a task is listed with the reason), the
// models it names or matches, no engine default and no model typed in; a choice made outside it
// is not carried in.
func TestDispatchFormInABoundary(t *testing.T) {
	m, f := boundaryForm(t, 120, 38)
	form := m.disp.form
	if form.at != fixFolder || form.engine != "claude" || form.model != "acme/secure-large" {
		t.Fatalf("the form in the boundary's folder: %+v", form)
	}
	got := menuSnapshot(m)
	for _, want := range []string{"New session in  🔒 FINANCE", "Only what the boundary allows is offered.", "‹ acme/secure-large ›", "/work/billing  ⎇ main"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q:\n%s", want, got)
		}
	}
	// The models: the default, then the listed one a pattern matches; never opus, never a typed id.
	m = formPress(m, "up")
	var models []string
	for range 3 {
		m = formPress(m, "right")
		models = append(models, m.disp.form.model)
	}
	if strings.Join(models, ",") != "acme/secure-small,acme/secure-large,acme/secure-small" {
		t.Errorf("the models offered: %q", models)
	}
	// ⏎ lists the same two under the field, with no row to type an id from; one used before
	// outside the boundary, or an alias, is not offered either.
	m.disp.known = map[string]dispatchKnown{"claude": {used: []string{"opus-4-8", "acme/other"}, aliases: []string{"opus"}}}
	m = formPress(m, "enter")
	if got := menuSnapshot(m); !m.disp.form.models || strings.Join(m.modelRows(), ",") != "acme/secure-large,acme/secure-small" ||
		!strings.Contains(got, "▸ ● acme/secure-small") || strings.Contains(got, "other…") || strings.Contains(got, "opus") || strings.Contains(got, "○ default") {
		t.Errorf("the model list in a boundary: %q\n%s", m.modelRows(), got)
	}
	if m = formPress(m, "up", "enter"); m.disp.form.model != "acme/secure-large" || m.disp.form.inline() {
		t.Errorf("a model taken from the boundary's list: %+v", m.disp.form)
	}
	// The engines: the boundary's two, and no other. opencode takes a task as its first message
	// and its model from its project's file, in a boundary as anywhere: none is chosen here.
	m = formPress(m, "up", "right")
	if got := menuSnapshot(m); m.disp.form.engine != "opencode" || m.disp.form.model != "" || !strings.Contains(got, "model from opencode.json") {
		t.Errorf("opencode in a boundary: %+v\n%s", m.disp.form.dispatchChoice, got)
	}
	if got := formPress(m, "down", "enter"); got.disp.form.inline() || !strings.Contains(got.note, "opencode starts on the model its project's opencode.json names") {
		t.Errorf("⏎ on opencode's model: %+v note %q", got.disp.form, got.note)
	}
	m = formPress(m, "right", "enter")
	if got := menuSnapshot(m); !strings.Contains(got, "● claude") || !strings.Contains(got, "○ opencode") || strings.Contains(got, "first message") || strings.Contains(got, "codex") || strings.Contains(got, "gemini") || m.disp.form.engine != "claude" {
		t.Errorf("the engine list in a boundary:\n%s", got)
	}
	m = typeText(formPress(m, "esc", "up"), "close the books")
	if m = pressEnter(m); len(f.started) != 1 || f.started[0] != (dispatchRequest{prompt: "close the books", dir: fixFolder, engine: "claude", model: "acme/secure-large"}) {
		t.Errorf("started %+v", f.started)
	}

	// A choice kept outside the boundary: codex on its own model becomes the boundary's.
	f.kept = dispatchChoice{engine: "codex", model: "acme/coder", dir: fixFolder}
	m, _, _ = dispatchMenuOn(t, f, 120, 38, 0)
	if m = formPress(m, menuDispatchKey); m.disp.form.engine != "claude" || m.disp.form.model != "acme/secure-large" || m.disp.engine != "codex" {
		t.Errorf("a choice from outside: form %+v saved %+v", m.disp.form.dispatchChoice, m.disp.dispatchChoice)
	}
	// A boundary that allows no engine that can take a task: nothing starts, and it says why.
	none := finance()
	none.rules.Engines = []string{"gemini"}
	f.bounds[fixFolder], f.started = none, nil
	m, _, _ = dispatchMenuOn(t, f, 120, 38, 0)
	m = pressEnter(typeText(formPress(m, menuDispatchKey), "x"))
	if len(f.started) != 0 || !strings.Contains(m.note, "this boundary allows no engine that can take a task (claude, codex, opencode)") || !strings.Contains(menuSnapshot(formPress(m, "down")), "none that can take a task") {
		t.Errorf("a boundary with no engine for a task: started %v note %q", f.started, m.note)
	}
	// Boundaries that cannot be read: the form says so, and the launch check is what refuses.
	f.bounds[fixFolder] = &dispatchBound{err: "boundaries.json: unexpected end of JSON input"}
	m, _, _ = dispatchMenuOn(t, f, 120, 38, 0)
	if got := menuSnapshot(formPress(m, menuDispatchKey)); !strings.Contains(got, "the boundaries could not be read: boundaries.json") {
		t.Errorf("unreadable boundaries are not said:\n%s", got)
	}
}
