package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	uitheme "partyline.sh/partyline/internal/theme"
)

// A day's row and a week's row of the bars, in the plain text of the screen.
var (
	usageDayRow  = regexp.MustCompile(`(?m)(Mon|Tue|Wed|Thu|Fri|Sat|Sun) \d\d-\d\d [▆▁]+ +\S+`)
	usageWeekRow = regexp.MustCompile(`(?m)\d\d-\d\d–\d\d-\d\d +[▆▁]+ +\S+`)
)

// How many days and weeks the bars take at each height.
func TestUsageScreenHistoryFallsBackByHeight(t *testing.T) {
	for rows, want := range map[int][2]int{40: {21, 8}, 31: {21, 7}, 28: {21, 4}, 27: {14, 8}, 26: {14, 8}, 21: {14, 4}, 20: {7, 8}, 14: {7, 4}, 13: {7, 0}, 8: {7, 0}, 3: {7, 0}} {
		if d, w := usageScreenHistory(rows); d != want[0] || w != want[1] {
			t.Errorf("%d rows: %d days and %d weeks, want %v", rows, d, w, want)
		}
	}
}

// A bar never touches the bar of the next row: it is drawn in the lower three quarters of a cell
// over a track at the bottom of the cell, never in a full-height block, and every cell of it is
// one of the two.
func TestUsageScreenBarsDoNotTouch(t *testing.T) {
	useTheme(t, "Midnight")
	f := newUsageFixture(t)
	f.seed()
	m := usageScreenFixture(t, f)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 144, Height: 45})
	m, cmd := usageScreenStep(t, next.(usageScreenModel), m.read(false))
	m, _ = usageScreenStep(t, m, cmd)
	got := usageScreenText(m)
	rows := usageDayRow.FindAllString(got, -1)
	if len(rows) != 21 {
		t.Fatalf("%d day rows:\n%s", len(rows), got)
	}
	// No glyph that fills a cell from top to bottom is drawn anywhere on the screen.
	if i := strings.IndexAny(got, "█▇▉▊▋▌▍▎▏"); i >= 0 {
		t.Errorf("a full-height block is drawn: %q", got[max(i-20, 0):i+3])
	}
	// Every bar is bar and track to the same width: the track runs to the end of each row.
	width := 0
	for _, row := range rows {
		bar := regexp.MustCompile(`[▆▁]+`).FindString(row)
		if n := len([]rune(bar)); width == 0 {
			width = n
		} else if n != width {
			t.Errorf("a bar of %d cells beside one of %d: %q", n, width, row)
		}
	}
}

// Today's bar is in the accent; the days before it are a softer tone, Saturdays and Sundays
// softer again; the last cell of a bar shows the eighths of a cell it covers.
func TestUsageScreenBarTones(t *testing.T) {
	st := gateStyle{uitheme.Default()}
	today, _ := usageDayTone(st, "2026-03-03", "2026-03-03")
	tuesday, _ := usageDayTone(st, "2026-02-24", "2026-03-03")
	saturday, _ := usageDayTone(st, "2026-02-28", "2026-03-03")
	if today != st.th.Focus || tuesday == today || saturday == tuesday || saturday == today {
		t.Errorf("tones: today %s, a weekday %s, a Saturday %s", today, tuesday, saturday)
	}
	// 9 of 64 across 8 cells is one cell and an eighth: one cell of the colour, one blended.
	bar := usageBar(st, 8, 9, 64, st.th.Focus, -1)
	whole := st.fg(st.th.Focus).Render(usageBarGlyph)
	if !strings.HasPrefix(bar, whole) || strings.Count(stripANSI(bar), usageBarGlyph) != 2 || strings.Count(stripANSI(bar), usageTrackGlyph) != 6 || strings.Count(bar, whole) != 1 {
		t.Errorf("9 of 64 in 8 cells: %q", bar)
	}
	// Nothing is drawn as nothing, something never as nothing, the top as every cell.
	for _, c := range []struct {
		v    int64
		bars int
	}{{0, 0}, {1, 1}, {64, 8}} {
		if n := strings.Count(stripANSI(usageBar(st, 8, c.v, 64, st.th.Focus, -1)), usageBarGlyph); n != c.bars {
			t.Errorf("%d of 64: %d cells of bar, want %d", c.v, n, c.bars)
		}
	}
}

// In the dark and the light theme, no row is wider than the window at any of the golden sizes.
func TestUsageScreenWidthBothThemes(t *testing.T) {
	for _, name := range []string{"Midnight", "Daylight"} {
		f := newUsageFixture(t) // a home of its own: the theme is chosen in it
		if err := os.MkdirAll(filepath.Dir(themePath()), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(themePath(), []byte(name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if tmuxTheme().Dark != (name == "Midnight") {
			t.Fatalf("fixture: %s is not the theme", name)
		}
		f.seed()
		for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
			m := usageScreenFixture(t, f)
			next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			m, cmd := usageScreenStep(t, next.(usageScreenModel), m.read(false))
			m, _ = usageScreenStep(t, m, cmd)
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != size[1] {
				t.Errorf("%s %dx%d: %d rows", name, size[0], size[1], len(lines))
			}
			for _, line := range lines {
				if w := ansix.StringWidth(line); w > size[0] {
					t.Errorf("%s %dx%d: a row is %d wide", name, size[0], size[1], w)
				}
			}
		}
	}
}
