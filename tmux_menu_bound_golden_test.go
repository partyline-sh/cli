package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// With no boundary declared the Sessions screen is the one the menu goldens hold: no row is
// added, and the one change is the B hint at the end of the keys, which shows only where the
// line has room for it (it does not at 80 columns, so nothing there moves).
func TestMenuWithoutBoundariesIsUnchanged(t *testing.T) {
	motionEnv(t)
	for _, size := range [][2]int{{80, 24}, {120, 38}, {60, 20}} {
		m, _ := testMenu(t, "%2")
		m = m.withBoundaries((&fakeBound{}).acts())
		nm, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		got := menuSnapshot(nm.(menuModel))
		want, err := os.ReadFile(fmt.Sprintf("testdata/menu-popup-%dx%d.golden", size[0], size[1]))
		if err != nil {
			t.Fatal(err)
		}
		expect := string(want)
		if size[0] == 120 {
			expect = strings.Replace(expect, "x close tab   tab commands", "x close tab   tab commands   B boundary", 1)
		}
		if got != expect {
			t.Errorf("%dx%d with no boundary differs from the golden:\n%s", size[0], size[1], got)
		}
		for _, it := range nm.(menuModel).items {
			if it.onSessions {
				t.Errorf("%dx%d: a boundary row was added with none declared: %+v", size[0], size[1], it)
			}
		}
	}
}

// Each boundary screen at the sizes the menu goldens use.
func TestBoundaryScreensGolden(t *testing.T) {
	screens := []struct {
		name   string
		origin string
		keys   []string
	}{
		{"sessions-head", "%1", []string{"up"}},    // the boundary's row selected
		{"sessions-session", "%3", nil},            // a session above the boundary selected
		{"picker", "%2", []string{"B"}},            // B on a session in no boundary
		{"confirm", "%2", []string{"B", "enter"}},  // its folder has a session that must close
		{"refuse", "%3", []string{"B", "enter"}},   // codex is not allowed
		{"form-new", "%2", []string{"A"}},          // ⇧A
		{"form-edit", "%1", []string{"up", "e"}},   // e on the boundary's row
		{"detail", "%1", []string{"up", "enter"}},  // ⏎ on the boundary's row
		{"new-session", "%1", []string{"up", "n"}}, // n on the boundary's row
	}
	for _, s := range screens {
		for _, size := range [][2]int{{80, 24}, {120, 38}, {60, 20}} {
			m, _ := boundMenu(t, size[0], size[1], s.origin, fixGroups())
			m = boundPress(m, s.keys...)
			checkGolden(t, fmt.Sprintf("menu-bound-%s-%dx%d", s.name, size[0], size[1]), m)
		}
	}
}
