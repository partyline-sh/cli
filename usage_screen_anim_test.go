package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// usageScreenIndexing is the screen at 120x38 having drawn what the index holds and reading the
// rest; next is the reading it asked for.
func usageScreenIndexing(t *testing.T) (m usageScreenModel, next tea.Cmd) {
	t.Helper()
	useTheme(t, "Midnight")
	f := newUsageFixture(t)
	f.seed()
	m = usageScreenFixture(t, f)
	m.still = false
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
	m, next = usageScreenStep(t, sized.(usageScreenModel), m.read(false))
	if !m.indexing || !m.animating {
		t.Fatalf("the first reading did not start the animation: indexing %v, animating %v", m.indexing, m.animating)
	}
	return m, next
}

// While indexing, each frame moves the spinner and the wave along the bars and asks for the next
// one; keys are taken between frames as at any other time.
func TestUsageScreenAnimationAdvances(t *testing.T) {
	if usageScreenFrameEvery < time.Second/12 {
		t.Errorf("%v a frame is faster than 12 a second", usageScreenFrameEvery)
	}
	m, _ := usageScreenIndexing(t)
	seen := map[string]bool{}
	for i := range 3 {
		got := usageScreenText(m)
		if !strings.Contains(got, tabSpinner[i]+" indexing") {
			t.Errorf("frame %d: no %q:\n%s", i, tabSpinner[i]+" indexing", got)
		}
		if !strings.Contains(got, "▃") || !strings.Contains(got, "Reading the history") {
			t.Errorf("frame %d: no wave on the bars:\n%s", i, got)
		}
		seen[got] = true
		next, cmd := m.Update(usageScreenFrame{})
		m = next.(usageScreenModel)
		if cmd == nil || m.frames != i+1 {
			t.Fatalf("frame %d asked for no next frame (frames %d)", i, m.frames)
		}
	}
	if len(seen) != 3 {
		t.Errorf("three frames drew %d different screens", len(seen))
	}
	// On a later reading the figures are drawn and the wave runs along their tracks; keys are taken.
	m, cmd := usageScreenStep(t, m, m.read(true))
	if m.indexing || cmd == nil {
		t.Fatal("fixture: the reading did not complete")
	}
	next, _ := m.Update(usageScreenTick{})
	m = next.(usageScreenModel)
	if got := usageScreenText(m); !m.animating || !strings.Contains(got, "▃") || !strings.Contains(got, "TOP SESSIONS") {
		t.Errorf("a later reading: animating %v\n%s", m.animating, got)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if next.(usageScreenModel).sel != m.sel+1 {
		t.Error("a key was not taken while indexing")
	}
}

// The frame after the reading is done asks for no other and nothing moves; the next reading starts
// them again. With the motion preference still, none start.
func TestUsageScreenAnimationStops(t *testing.T) {
	m, reading := usageScreenIndexing(t)
	m, _ = usageScreenStep(t, m, reading)
	if m.indexing {
		t.Fatal("the reading did not complete")
	}
	got := usageScreenText(m)
	if strings.Contains(got, "▃") || strings.Contains(got, "indexing") {
		t.Errorf("the animation is drawn after the reading:\n%s", got)
	}
	next, cmd := m.Update(usageScreenFrame{})
	m = next.(usageScreenModel)
	if cmd != nil || m.animating {
		t.Fatalf("a frame after the reading asked for another (animating %v)", m.animating)
	}
	// The next reading, every quarter of a minute, starts the frames again.
	next, cmd = m.Update(usageScreenTick{})
	m = next.(usageScreenModel)
	if _, batch := cmd().(tea.BatchMsg); !m.animating || !batch {
		t.Errorf("the next reading did not start the frames: animating %v", m.animating)
	}

	still, _ := usageScreenIndexing(t)
	still.still, still.animating = true, false
	next, cmd = still.Update(usageScreenTick{})
	if s := next.(usageScreenModel); s.animating || strings.Contains(usageScreenText(s), tabSpinner[0]) || !strings.Contains(usageScreenText(s), "indexing") {
		t.Errorf("still: the screen moves\n%s", usageScreenText(s))
	}
	if _, batch := cmd().(tea.BatchMsg); batch {
		t.Error("still: a frame was asked for")
	}
}

// On a machine with no history the bars' tracks are drawn only for the first reading; the
// readings every quarter of a minute after it leave "No tokens have been counted yet" in place.
func TestUsageScreenEmptyReadsOnce(t *testing.T) {
	f := newUsageFixture(t)
	m := usageScreenFixture(t, f)
	m.still = false
	m, cmd := usageScreenStep(t, m, m.read(false))
	if got := usageScreenText(m); !strings.Contains(got, "Reading the history") {
		t.Fatalf("the first reading of an empty index:\n%s", got)
	}
	m, _ = usageScreenStep(t, m, cmd)
	next, _ := m.Update(usageScreenTick{})
	if got := usageScreenText(next.(usageScreenModel)); strings.Contains(got, "Reading the history") || !strings.Contains(got, "No tokens have been counted yet.") {
		t.Errorf("a later reading of an empty index:\n%s", got)
	}
}
