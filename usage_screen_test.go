package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// usageScreenFixture is the Usage screen over the fixture's index, with the given sessions open
// in Partyline and two accounts' limits read. Nothing has been read into it yet.
func usageScreenFixture(t *testing.T, f *usageFixture, open ...string) usageScreenModel {
	t.Helper()
	prev := usageScreenOpen
	t.Cleanup(func() { usageScreenOpen = prev })
	usageScreenOpen = func() map[string]bool {
		out := map[string]bool{}
		for _, id := range open {
			out[id] = true
		}
		return out
	}
	m := newUsageScreenModel(usageScreenActions{read: usageScreenReadIndex, now: func() time.Time { return f.now }})
	used := func(v float64) *float64 { return &v }
	m.chrome.limits = menuQuota{
		{Label: "Claude", Quota: quotaSnapshot{At: f.now, Week: &quotaWindow{Used: used(81)}, Five: &quotaWindow{Used: used(40)}}},
		{Label: "Codex", Quota: quotaSnapshot{At: f.now, Week: &quotaWindow{Used: used(53)}}},
	}
	m.chrome.counts = map[screenID]int{screenLoops: 1}
	// A frame is handed over at once: no test waits on the clock for one.
	frames := usageScreenFrames
	t.Cleanup(func() { usageScreenFrames = frames })
	usageScreenFrames = func() tea.Cmd { return func() tea.Msg { return usageScreenFrame{} } }
	return m
}

// usageScreenStep runs a command the screen returned and gives the screen its message.
func usageScreenStep(t *testing.T, m usageScreenModel, cmd tea.Cmd) (usageScreenModel, tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("the screen asked for nothing")
	}
	msg := cmd()
	// A reading asked for with the animation's first frame: the reading is the step.
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if c == nil {
				continue
			}
			if r, ok := c().(usageScreenRead); ok {
				msg = r
			}
		}
	}
	next, after := m.Update(msg)
	return next.(usageScreenModel), after
}

func usageScreenText(m usageScreenModel) string {
	lines := strings.Split(gateANSI.ReplaceAllString(m.View().Content, ""), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

// The Usage screen at the four sizes, from a fixture index.
func TestUsageScreenGolden(t *testing.T) {
	useTheme(t, "Midnight") // before the fixture: both set the home
	f := newUsageFixture(t)
	f.seed()
	f.loopFixture("a1b2c3", "/work/loop-tree")
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
		m := usageScreenFixture(t, f, usageOpenKey("claude", "sess-a"))
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(usageScreenModel)
		// What the index holds is drawn at once, and the screen says it is reading the rest.
		m, cmd := usageScreenStep(t, m, m.read(false))
		if !m.indexing || !strings.Contains(usageScreenText(m), "indexing") {
			t.Fatalf("%dx%d: the first reading does not say indexing:\n%s", size[0], size[1], usageScreenText(m))
		}
		m, cmd = usageScreenStep(t, m, cmd)
		if m.indexing || cmd == nil || strings.Contains(usageScreenText(m), "indexing") {
			t.Fatalf("%dx%d: a complete reading still says indexing, or nothing reads again", size[0], size[1])
		}
		raw := m.View().Content
		lines := strings.Split(raw, "\n")
		if len(lines) != size[1] {
			t.Errorf("%dx%d: %d rows", size[0], size[1], len(lines))
		}
		for _, line := range lines {
			if ansix.StringWidth(line) > size[0] {
				t.Errorf("%dx%d: a row is %d wide", size[0], size[1], ansix.StringWidth(line))
			}
		}
		got := usageScreenText(m)
		classes := []string{"input", "cache write", "cache read", "output"}
		if size[0] < 80 {
			classes = []string{"input", "cache wr", "cache rd", "output"} // narrower columns, shorter names
		}
		for _, want := range append(classes, "U Usage", "S O J L U D W switch screen · W web page", "Today", "Last 7 days", "PER DAY", "TOP PROJECTS", "TOP MODELS", "Claude", "Codex", "Mon 03-02", usageScreenLegend) {
			if !strings.Contains(got, want) {
				t.Errorf("%dx%d: no %q", size[0], size[1], want)
			}
		}
		// Three weeks of days and the weeks under them where they fit, two weeks of days at
		// 120x38, one week on the short windows (usageScreenHistory).
		wantDays, wantWeeks := map[int]int{45: 21, 38: 14, 24: 7, 20: 7}[size[1]], map[int]int{45: 7, 38: 8}[size[1]]
		if days := len(usageDayRow.FindAllString(got, -1)); days != wantDays {
			t.Errorf("%dx%d: %d day bars, want %d", size[0], size[1], days, wantDays)
		}
		if weeks := len(usageWeekRow.FindAllString(got, -1)); weeks != wantWeeks || (weeks > 0) != strings.Contains(got, fmt.Sprintf("LAST %d WEEKS", wantWeeks)) {
			t.Errorf("%dx%d: %d week bars, want %d", size[0], size[1], weeks, wantWeeks)
		}
		// Every engine is listed under the bars where they fit (60x20 has no room for them).
		if size[1] > 20 && !(strings.Contains(got, "BY ENGINE") && strings.Contains(got, "codex") && strings.Contains(got, "claude")) {
			t.Errorf("%dx%d: no engine list with both engines", size[0], size[1])
		}
		// 60x20 gives up the session list, and nothing else; the others keep it.
		if has := strings.Contains(got, "TOP SESSIONS"); has != (size[1] > 20) {
			t.Errorf("%dx%d: session list shown = %v", size[0], size[1], has)
		}
		if usageMoney.MatchString(got) {
			t.Errorf("%dx%d: the screen says something about money", size[0], size[1])
		}
		golden := fmt.Sprintf("testdata/usage-screen-%dx%d.golden", size[0], size[1])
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
	}

	// An empty index draws the empty state.
	empty := newUsageFixture(t)
	m := usageScreenFixture(t, empty)
	m, cmd := usageScreenStep(t, m, m.read(false))
	m, _ = usageScreenStep(t, m, cmd)
	got := usageScreenText(m)
	if !strings.Contains(got, "No tokens have been counted yet.") || strings.Contains(got, "TOP MODELS") {
		t.Errorf("an empty index:\n%s", got)
	}
	const golden = "testdata/usage-screen-empty-80x24.golden"
	if *updateLoopsTab {
		_ = os.WriteFile(golden, []byte(got), 0o644)
	}
	if want, err := os.ReadFile(golden); err != nil || got != string(want) {
		t.Errorf("%s changed (%v):\n%s", golden, err, got)
	}
}

// ⏎ on a session row switches to it when it is open in Partyline, and otherwise does nothing and
// the hint says so. The arrows move within the rows drawn.
func TestUsageScreenEnterSwitchesToAnOpenSession(t *testing.T) {
	useTheme(t, "Midnight")
	f := newUsageFixture(t)
	f.seed()
	f.loopFixture("a1b2c3", "/work/loop-tree")
	m := usageScreenFixture(t, f, usageOpenKey("claude", "sess-a"))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
	m, cmd := usageScreenStep(t, next.(usageScreenModel), m.read(false))
	m, _ = usageScreenStep(t, m, cmd)
	press := func(m usageScreenModel, k tea.KeyPressMsg) (usageScreenModel, tea.Cmd) {
		next, cmd := m.Update(k)
		return next.(usageScreenModel), cmd
	}
	enter, down := tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyDown}
	// The rows are ordered by use: the loop, the codex session (not open), the claude one (open).
	wants := []struct {
		key, hint string
		switches  bool
	}{
		{"loop a1b2c3", "⏎ does nothing: a loop is not a session", false},
		{"cdx-1", "⏎ does nothing: that session is not open", false},
		{"sess-a", "⏎ switch to it", true},
	}
	for i, want := range wants {
		row, ok := m.selected()
		if !ok || row.Key != want.key || !strings.Contains(usageScreenText(m), want.hint) {
			t.Fatalf("row %d: selected %q (%v), want %q with the hint %q:\n%s", i, row.Key, ok, want.key, want.hint, usageScreenText(m))
		}
		after, cmd := press(m, enter)
		if switched := after.pick != nil && isQuit(cmd); switched != want.switches {
			t.Errorf("⏎ on %s: switched = %v", want.key, switched)
		}
		if want.switches && (after.pick.Engine != "claude" || after.pick.Key != "sess-a") {
			t.Errorf("⏎ asked for %+v", after.pick)
		}
		m, _ = press(m, down)
	}
	if m.sel != len(wants)-1 {
		t.Errorf("down moved past the last row drawn: %d", m.sel)
	}
	if after, cmd := press(m, tea.KeyPressMsg{Code: tea.KeyEscape}); !isQuit(cmd) || after.pick != nil || after.chrome.to != "" {
		t.Error("esc did not just close the screen")
	}
}

// The Usage key on another screen opens the Usage screen, through the window's own opener, and a
// screen key there goes back. The screen is not built here: what is asserted is which popup
// runScreens opens.
func TestUsageScreenOpensThroughRunScreens(t *testing.T) {
	jobs := screenFixtures(t)[screenJobs].(jobsTabModel)
	next, cmd := jobs.Update(screenKeyMsg("U"))
	asked := screenAsked(t, next)
	if asked != screenUsage || !isQuit(cmd) {
		t.Fatalf("U on Jobs asked for %q, quit %v", asked, isQuit(cmd))
	}
	log := fixtureFake(t)
	// The first popup (Jobs) leaves what the key asked for; the second (Usage) asks for Jobs back.
	t.Setenv("SCREEN_SWITCHES", string(asked)+" J")
	if err := runScreens(screenJobs); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	var opened []string
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(line, "display-popup") {
			continue
		}
		if !strings.Contains(line, "-e "+screenSwitchEnv+"=") {
			t.Errorf("opened without a way to ask for a screen: %s", line)
		}
		opened = append(opened, line[strings.LastIndex(line, " ptln ")+1:])
		if i := strings.LastIndex(line, "/"); i >= 0 {
			opened[len(opened)-1] = strings.Join(strings.Fields(line[i:])[1:], " ")
		}
	}
	want := []string{"jobs tab", "tmux --usage-tui", "jobs tab"}
	if strings.Join(opened, ",") != strings.Join(want, ",") {
		t.Fatalf("opened %v, want %v\n%s", opened, want, b)
	}
	if !strings.Contains(string(b), "☎ usage ") {
		t.Errorf("the Usage popup has no title:\n%s", b)
	}
}

// A reading that fails is said on the screen and tried again; the cursor stays on its session when
// a reading reorders the list; and ⏎ on a session that has just closed says so and closes nothing.
func TestUsageScreenRecoversAndFollowsItsRow(t *testing.T) {
	useTheme(t, "Midnight")
	f := newUsageFixture(t)
	f.seed()
	f.loopFixture("a1b2c3", "/work/loop-tree")
	m := usageScreenFixture(t, f, usageOpenKey("claude", "sess-a"))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
	m, cmd := usageScreenStep(t, next.(usageScreenModel), m.read(false))
	m, _ = usageScreenStep(t, m, cmd)

	// A failed reading: the reason is drawn, and another reading is scheduled, which clears it.
	failed, again := m.Update(usageScreenRead{err: os.ErrPermission, advanced: true})
	if !strings.Contains(usageScreenText(failed.(usageScreenModel)), "the usage index could not be read") || again == nil {
		t.Fatalf("after a failed reading: scheduled %v\n%s", again != nil, usageScreenText(failed.(usageScreenModel)))
	}
	m, _ = usageScreenStep(t, failed.(usageScreenModel), m.read(true))
	if m.failed != "" || strings.Contains(usageScreenText(m), "could not be read") {
		t.Error("the screen did not recover with the next reading")
	}

	// The cursor is on sess-a, the third row. A reading puts sess-a first: the cursor goes with it.
	down := tea.KeyPressMsg{Code: tea.KeyDown}
	for range 2 {
		next, _ := m.Update(down)
		m = next.(usageScreenModel)
	}
	if row, _ := m.selected(); row.Key != "sess-a" {
		t.Fatalf("fixture: the cursor is on %q", row.Key)
	}
	reordered := m.data
	rows := append([]usageLine{}, reordered.session.Rows...)
	rows[0], rows[2] = rows[2], rows[0]
	reordered.session.Rows = rows
	next, _ = m.Update(usageScreenRead{data: reordered, advanced: true})
	m = next.(usageScreenModel)
	if row, _ := m.selected(); row.Key != "sess-a" || m.sel != 0 {
		t.Fatalf("after the list was reordered the cursor is on %q (row %d)", row.Key, m.sel)
	}

	// The reading says sess-a is open; by the time ⏎ is pressed it has closed.
	m.act.open = func() map[string]bool { return map[string]bool{} }
	after, quit := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	closed := after.(usageScreenModel)
	if isQuit(quit) || closed.pick != nil || !strings.Contains(usageScreenText(closed), "that session is no longer open in Partyline") {
		t.Errorf("⏎ on a session that just closed: quit %v, pick %v\n%s", isQuit(quit), closed.pick, usageScreenText(closed))
	}
	m.act.open = func() map[string]bool { return map[string]bool{usageOpenKey("claude", "sess-a"): true} }
	if after, quit := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); !isQuit(quit) || after.(usageScreenModel).pick.Key != "sess-a" {
		t.Error("⏎ on an open session did not switch to it")
	}
}
