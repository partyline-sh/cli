package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A session in a boundary shows the lock and the boundary's label; one its engine records on a
// model outside the list reads OUTSIDE ITS BOUNDARY; a row that is neither is as it was. The
// goldens hold all three beside a phone-enabled row at every popup size, with the boundary row
// selected so the line naming the allowed models is drawn.
func TestMenuMarksBoundarySessions(t *testing.T) {
	motionEnv(t)
	t.Setenv("HOME", t.TempDir())
	inside, outside := resolveDir(t.TempDir()), resolveDir(t.TempDir())
	declareBoundaries(t, boundary{Path: inside, Label: "secure work", Engines: []string{"opencode", "codex"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})

	// The marks come from the boundary itself: its label and models, and the model the session is on.
	in := boundaryMarkFor(tmuxMenuItem{paneID: "%1", dir: inside + "/api", engine: "codex"}, "acme/secure-large")
	if want := (boundaryMark{in: true, path: inside, group: inside, label: "secure work", allows: "acme/secure-*", model: "acme/secure-large"}); in != want {
		t.Fatalf("a session in the boundary: %+v", in)
	}
	wrong := boundaryMarkFor(tmuxMenuItem{paneID: "%2", dir: inside, engine: "codex"}, "other/large")
	if !wrong.outside || wrong.model != "other/large" {
		t.Fatalf("a session on a model the boundary does not list: %+v", wrong)
	}
	if mark := boundaryMarkFor(tmuxMenuItem{paneID: "%3", dir: outside, engine: "codex"}, "other/large"); mark != (boundaryMark{}) {
		t.Fatalf("a session outside every boundary is marked: %+v", mark)
	}
	if mark := boundaryMarkFor(tmuxMenuItem{paneID: "%4", dir: inside, engine: "gemini"}, ""); !mark.in || mark.outside || mark.model != "" {
		t.Fatalf("a session whose model is not known: %+v", mark)
	}

	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
		items := []tmuxMenuItem{
			{label: "acme api", key: "1", num: "1", paneID: "%1", status: "waiting", dir: "/work/secure/api", model: "acme/secure-large", bound: in},
			{label: "acme web", key: "2", num: "2", paneID: "%2", status: "active", dir: "/work/secure", model: "other/large", bound: wrong},
			{label: "notes", key: "3", num: "3", paneID: "%3", dir: "/work/notes", phone: true},
		}
		m := newMenuModel(append(items, tmuxCommandItems("ptln")...), "%1", menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }})
		nm, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		got := menuSnapshot(nm.(menuModel))
		golden := fmt.Sprintf("testdata/menu-boundary-%dx%d.golden", size[0], size[1])
		if *updateLoopsTab {
			_ = os.WriteFile(golden, []byte(got), 0o644)
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("%v (generate with -update-loops-tab)", err)
		}
		if got != string(want) {
			t.Errorf("%s changed:\n%s", golden, got)
		}
		var locked, flagged, plain, detail string
		for _, line := range strings.Split(got, "\n") {
			switch {
			case strings.Contains(line, "acme api"):
				locked = line
			case strings.Contains(line, "acme web"):
				flagged = line
			case strings.Contains(line, "notes"):
				plain = line
			case strings.Contains(line, "secure work allows"):
				detail = line
			}
		}
		if !strings.Contains(locked, "🔒 secure work") || !strings.Contains(flagged, "OUTSIDE ITS") || strings.Contains(plain, "🔒") || !strings.Contains(plain, "☎") {
			t.Errorf("%dx%d rows:\n%s\n%s\n%s", size[0], size[1], locked, flagged, plain)
		}
		if !strings.Contains(detail, "🔒 secure work allows acme/secure-*") {
			t.Errorf("%dx%d: no line names the allowed models:\n%s", size[0], size[1], got)
		}
	}
	// Selecting the row that is outside says so on that line; a row in no boundary has no line.
	items := []tmuxMenuItem{{label: "acme web", num: "2", paneID: "%2", bound: wrong}, {label: "notes", num: "3", paneID: "%3"}}
	m := newMenuModel(items, "%2", menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }})
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if got := menuSnapshot(nm.(menuModel)); !strings.Contains(got, "OUTSIDE ITS BOUNDARY: on other/large; secure work allows acme/secure-*") {
		t.Errorf("the outside row selected:\n%s", got)
	}
	m = newMenuModel(items, "%3", menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }})
	nm, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if got := menuSnapshot(nm.(menuModel)); strings.Contains(got, " allows ") {
		t.Errorf("a row in no boundary selected:\n%s", got)
	}
}
