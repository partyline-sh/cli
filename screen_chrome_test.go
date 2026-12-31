package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"

	uitheme "partyline.sh/partyline/internal/theme"
)

func chromeFixture() screenChrome {
	used := func(p float64) *quotaWindow {
		return &quotaWindow{Used: &p, Reset: time.Now().Add(24 * time.Hour).Unix()}
	}
	return screenChrome{
		limits: menuQuota{{Label: "Claude", Quota: quotaSnapshot{Week: used(81)}}, {Label: "Codex", Quota: quotaSnapshot{Week: used(53)}}, {Label: "Codex /other"}},
		counts: map[screenID]int{screenSessions: 1, screenJobs: 2, screenLoops: 1},
	}
}

// The header at the window's full size: the brand and the limits, a blank row, the strip, a rule.
func TestScreenChromeHeader(t *testing.T) {
	st := gateStyle{uitheme.Default()}
	lines := chromeFixture().header(st, screenAll, 120, 43, 0)
	plain := strings.Split(ansix.Strip(strings.Join(lines, "\n")), "\n")
	if len(plain) != screenChromeTop(43) || len(plain) != 4 {
		t.Fatalf("%d header rows, screenChromeTop says %d", len(plain), screenChromeTop(43))
	}
	if !strings.HasPrefix(plain[0], "☎ partyline") || !strings.HasSuffix(plain[0], "Claude 19% week   Codex 47% week") || ansix.StringWidth(plain[0]) != 120 {
		t.Errorf("brand row: %q", plain[0])
	}
	if strings.Contains(plain[0], "other") {
		t.Errorf("an account with no reading is shown: %q", plain[0])
	}
	if plain[1] != "" || plain[2] != " S Sessions 1    O All sessions     J Jobs 2    L Loops 1    U Usage    D Boundaries    W Web page ↗" || plain[3] != strings.Repeat("─", 120) {
		t.Errorf("strip:\n%s", strings.Join(plain, "\n"))
	}
	// 19% left is low and drawn in the warning colour; 47% is not.
	warn := st.fg(st.th.Warning).Render("19%")
	if !strings.Contains(lines[0], warn) || strings.Contains(lines[0], st.fg(st.th.Warning).Render("47%")) {
		t.Errorf("the low limit is not marked, or the other is: %q", lines[0])
	}
	// The screen showing is the reversed one, and counts what it shows itself.
	if !strings.Contains(lines[2], st.fg(st.th.Focus).Bold(true).Reverse(true).Render(" O All sessions ")) {
		t.Errorf("All sessions is not highlighted: %q", lines[2])
	}
	own := ansix.Strip(chromeFixture().header(st, screenJobs, 120, 43, 5)[2])
	if !strings.Contains(own, "J Jobs  5") {
		t.Errorf("Jobs does not show its own count: %q", own)
	}
	read := ansix.Strip(chromeFixture().header(st, screenJobs, 120, 43, -1)[2])
	if !strings.Contains(read, "J Jobs  2") {
		t.Errorf("Jobs with nothing of its own to count does not show the count read: %q", read)
	}
}

// A short or narrow window keeps the strip and never draws past its width.
func TestScreenChromeHeaderFits(t *testing.T) {
	st := gateStyle{uitheme.Default()}
	for _, size := range [][2]int{{140, 43}, {116, 36}, {76, 22}, {56, 18}, {30, 10}, {8, 4}, {1, 1}} {
		for _, on := range screenOrder {
			lines := chromeFixture().header(st, on, size[0], size[1], 3)
			if len(lines) != screenChromeTop(size[1]) {
				t.Fatalf("%v: %d rows, screenChromeTop says %d", size, len(lines), screenChromeTop(size[1]))
			}
			for _, line := range lines {
				if ansix.StringWidth(line) > size[0] {
					t.Errorf("%v on %s: %d cells: %q", size, on, ansix.StringWidth(line), ansix.Strip(line))
				}
			}
			if strip := ansix.Strip(strings.Join(lines, "\n")); size[0] >= 40 && !strings.Contains(strip, string(on)+" "+screenNames[on]) { // five keys, three counts and a name need 37 cells
				t.Errorf("%v: the screen showing is not named: %q", size, strip)
			}
		}
	}
	short := ansix.Strip(chromeFixture().header(st, screenLoops, 76, 22, 1)[0])
	// With six screens the names no longer fit beside the brand at 76 cells: by the strip's own
	// rule only the screen showing keeps its name there. A wider window names them all.
	if short != "☎ partyline    S 1    O    J 2    L Loops  1    U    D    W ↗" {
		t.Errorf("short window: %q", short)
	}
	if wide := ansix.Strip(chromeFixture().header(st, screenLoops, 116, 36, 1)[0]); !strings.HasPrefix(wide, "☎ partyline    S Sessions 1    O All sessions    J Jobs 2    L Loops  1    U Usage") {
		t.Errorf("a wider short window lost the brand or a name: %q", wide)
	}
}

// Outside the window there is no other screen: none is named and no switch is offered. ⇧W is: the
// web page needs no window.
func TestScreenChromeSolo(t *testing.T) {
	st := gateStyle{uitheme.Default()}
	c := chromeFixture()
	c.solo = true
	if strip := ansix.Strip(c.header(st, screenLoops, 120, 43, 1)[2]); strip != " L Loops  1    W Web page ↗" {
		t.Errorf("solo strip: %q", strip)
	}
	if line := ansix.Strip(c.keysLine(st, 120, screenKeys{search: true, esc: "close"}, true)); line != "W web page   / search   esc close" {
		t.Errorf("solo keys: %q", line)
	}
}

func TestScreenChromeKeysLine(t *testing.T) {
	st := gateStyle{uitheme.Default()}
	c := screenChrome{}
	for _, tc := range []struct {
		keys      screenKeys
		switching bool
		want      string
	}{
		{screenKeys{search: true, help: true, esc: "close"}, true, "S O J L U D W switch screen · W web page   / search   ? keys   esc close"},
		{screenKeys{esc: "back"}, true, "S O J L U D W switch screen · W web page   esc back"},
		{screenKeys{esc: "clear"}, false, "esc clear"}, // a search box has the letters
		{screenKeys{}, false, ""},
	} {
		if got := ansix.Strip(c.keysLine(st, 120, tc.keys, tc.switching)); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.keys, got, tc.want)
		}
	}
	if got := c.keysLine(st, 20, screenKeys{search: true, help: true, esc: "close"}, true); ansix.StringWidth(got) > 20 {
		t.Errorf("keys line is %d cells in 20", ansix.StringWidth(got))
	}
}

// The counts and limits are read by a command, by a program's screen only, and read again later.
func TestScreenChromeLoads(t *testing.T) {
	reads := 0
	old := screenChromeRead
	screenChromeRead = func(on screenID) screenChromeLoaded {
		reads++
		return screenChromeLoaded{limits: chromeFixture().limits, counts: map[screenID]int{screenLoops: 3}}
	}
	defer func() { screenChromeRead = old }()

	if cmd := (screenChrome{}).load(screenJobs); cmd != nil || reads != 0 {
		t.Fatal("a fixture's chrome reads the machine")
	}
	for _, on := range screenOrder {
		m := screenFixtures(t)[on]
		c := screenChrome{reads: true}
		next, cmd := m.Update(c.load(on)())
		if cmd == nil {
			t.Fatalf("%s: nothing scheduled to read again", on)
		}
		var got screenChrome
		switch v := next.(type) {
		case menuModel:
			got = v.chrome
		case launcherPopup:
			got = v.chrome
		case jobsTabModel:
			got = v.chrome
		case tabModel:
			got = v.chrome
		case usageScreenModel:
			got = v.chrome
		}
		if got.counts[screenLoops] != 3 {
			t.Errorf("%s: the counts read were not kept: %v", on, got.counts)
		}
		if len(got.limits) == 0 {
			t.Errorf("%s: the limits read were not kept", on)
		}
		if _, cmd := next.Update(screenChromeTick{}); cmd != nil {
			t.Errorf("%s: a fixture's chrome read again", on)
		}
	}
	// A screen in a program reads again on the tick.
	c := screenChrome{reads: true}
	before := reads
	cmd, ok := c.update(screenJobs, screenChromeTick{})
	if !ok || cmd == nil {
		t.Fatal("the tick does not read again")
	}
	if _, isLoaded := cmd().(screenChromeLoaded); !isLoaded || reads != before+1 {
		t.Fatal("the tick's command did not read")
	}
	if _, ok := c.update(screenJobs, tea.KeyPressMsg{}); ok {
		t.Fatal("the chrome took a key")
	}
}

// Each screen draws the same first rows and ends on the shared keys, at the window's full size
// and at the smallest the goldens cover.
func TestScreensShareTheChrome(t *testing.T) {
	for _, size := range [][2]int{{142, 43}, {80, 24}} {
		for _, on := range screenOrder {
			next, _ := screenFixtures(t)[on].Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			lines := strings.Split(ansix.Strip(next.View().Content), "\n")
			if len(lines) > size[1] {
				t.Errorf("%s %v: %d rows", on, size, len(lines))
			}
			top := strings.Join(lines[:screenChromeTop(size[1])], "\n")
			if !strings.Contains(lines[0], "☎ partyline") || !strings.Contains(top, string(on)+" "+screenNames[on]) || !strings.Contains(top, "────") {
				t.Errorf("%s %v: header:\n%s", on, size, top)
			}
			if last := lines[len(lines)-1]; len(lines) != size[1] || !strings.Contains(last, "S O J L U D W switch screen · W web page") || !strings.Contains(last, "esc close") {
				t.Errorf("%s %v: %d rows, the last %q", on, size, len(lines), last)
			}
			for _, line := range lines {
				if ansix.StringWidth(line) > size[0] {
					t.Errorf("%s %v: a row of %d cells", on, size, ansix.StringWidth(line))
				}
			}
		}
	}
}
