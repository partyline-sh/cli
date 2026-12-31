package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
	uitheme "partyline.sh/partyline/internal/theme"
)

// tableRows are sessions whose titles, folders and models differ in length, two of them on the
// phone, and the first n of extra plain sessions after them.
func tableRows(n int) []tmuxMenuItem {
	items := []tmuxMenuItem{
		{label: "acme api", key: "1", num: "1", paneID: "%1", dir: "/work/acme/api", model: "acme/secure-large", status: "waiting", phone: true},
		{label: "acme web frontend", key: "2", num: "2", paneID: "%2", dir: "/work/acme/web", model: "acme/coder", status: "active", elapsed: "37s", activity: "Running"},
		{label: "notes", key: "3", num: "3", paneID: "%3", dir: "/work/notes", model: "acme/coder-mini", phone: true},
		{label: "a session whose title runs on past its column", key: "4", num: "4", paneID: "%4", dir: "/work/a/folder/deep/enough/to/be/cut/short/here", engine: "codex"},
	}
	for i := 0; i < n; i++ {
		num := fmt.Sprint(len(items) + 1)
		items = append(items, tmuxMenuItem{label: "extra " + num, num: num, paneID: "%" + num, dir: "/work/extra", engine: "claude"})
	}
	return items
}

// tableMenu is the menu over tableRows in theme th, with two accounts' limits read.
func tableMenu(t *testing.T, th uitheme.Theme, extra, w, h int) menuModel {
	t.Helper()
	motionEnv(t)
	m := newMenuModel(append(tableRows(extra), tmuxCommandItems("ptln")...), "%2", menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }})
	used := func(v float64) *float64 { return &v }
	m.limits = menuQuota{
		{Label: "Claude", Quota: quotaSnapshot{At: time.Now(), Week: &quotaWindow{Used: used(81)}, Five: &quotaWindow{Used: used(40)}}},
		{Label: "Codex", Quota: quotaSnapshot{At: time.Now(), Week: &quotaWindow{Used: used(53)}}},
	}
	nm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m = nm.(menuModel)
	m.motion.paint = th
	return m
}

// The rows are a table: at every size the folder starts at the same cell in every row that shows
// one, the screen keeps its width in both themes, and nothing is lost but blank rows.
func TestMenuTableGolden(t *testing.T) {
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
		for _, th := range []uitheme.Theme{uitheme.Default(), uitheme.Light()} {
			m := tableMenu(t, th, 0, size[0], size[1])
			raw := m.View().Content
			lines := strings.Split(raw, "\n")
			if len(lines) != size[1] {
				t.Errorf("%dx%d: %d rows", size[0], size[1], len(lines))
			}
			for _, line := range lines {
				if ansix.StringWidth(line) > size[0] {
					t.Errorf("%dx%d dark=%v: a row is %d wide", size[0], size[1], th.Dark, ansix.StringWidth(line))
				}
			}
		}
		m := tableMenu(t, uitheme.Default(), 0, size[0], size[1])
		got := menuSnapshot(m)
		starts := map[int]bool{}
		for _, line := range strings.Split(got, "\n") {
			if i := strings.Index(line, "/work/"); i >= 0 {
				starts[runewidth.StringWidth(line[:i])] = true
			}
		}
		if size[0] > 60 && len(starts) != 1 {
			t.Errorf("%dx%d: the folders start at cells %v\n%s", size[0], size[1], starts, got)
		}
		// At 80 columns and under, the row says what the session is doing in place of the word.
		working := "working 37s · Running"
		if size[0] <= 80 {
			working = "⠋ 37s · Running"
		}
		for _, want := range []string{"LIMITS", "Claude", "Codex", "OPEN TABS", "web page", "acme api", "acme web", "notes", "a session who", "needs you", working} {
			if !strings.Contains(got, want) {
				t.Errorf("%dx%d: no %q", size[0], size[1], want)
			}
		}
		golden := fmt.Sprintf("testdata/menu-table-%dx%d.golden", size[0], size[1])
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
}

// A blank row separates the limits, the heading, the web page line and the rows where there is
// room; a short window gives the blank rows up and keeps every row it had before.
func TestMenuBlankRowsGoFirst(t *testing.T) {
	roomy := strings.Split(menuSnapshot(tableMenu(t, uitheme.Default(), 0, 144, 45)), "\n")
	at := func(lines []string, prefix string) int {
		for i, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), prefix) {
				return i
			}
		}
		t.Fatalf("no %q", prefix)
		return -1
	}
	codex, heading, web, first := at(roomy, "Codex"), at(roomy, "OPEN TABS"), at(roomy, "⇧W web page"), at(roomy, "▌☎1")
	if heading != codex+2 || web != heading+2 || first != web+2 || roomy[codex+1] != "" || roomy[heading+1] != "" || roomy[web+1] != "" {
		t.Errorf("no blank row between the blocks:\n%s", strings.Join(roomy, "\n"))
	}
	// 80x24 has rows for 14 sessions with no blank row: all 14 are drawn, and no blank row is.
	short := menuSnapshot(tableMenu(t, uitheme.Default(), 10, 80, 24))
	lines := strings.Split(short, "\n")
	if strings.Contains(short, "more") || !strings.Contains(short, "extra 14") || lines[at(lines, "⇧W web page")+1] == "" {
		t.Errorf("a short window lost a row to a blank one:\n%s", short)
	}
}

// The ☎ is in the accent on a row that is not selected, and takes the selected row's own colour
// on the raised background when it is.
func TestMenuPhoneGlyphColour(t *testing.T) {
	st := gateStyle{uitheme.Default()}
	it := tableRows(0)[0] // waiting, on the phone
	tbl := menuTableFor([]tmuxMenuItem{it}, 100)
	accent := st.fg(st.th.Focus).Render("☎")
	off := compactSessionRow(st, it, false, tbl, 100)
	if !strings.Contains(off, accent) {
		t.Errorf("unselected: the ☎ is not in the accent: %q", off)
	}
	on := compactSessionRow(st, it, true, tbl, 100)
	selected := st.fg(st.th.Warning).Background(lipgloss.Color(st.th.Raised)).Render("☎")
	if strings.Contains(on, accent) || !strings.Contains(on, selected) {
		t.Errorf("selected: the ☎ does not take the row's colour: %q", on)
	}
	if stripANSI(on) == "" || strings.Index(stripANSI(on), "☎") != strings.Index(stripANSI(off), "☎") {
		t.Errorf("the ☎ moved: %q %q", stripANSI(on), stripANSI(off))
	}
}

// Ten sessions in a 45-row window have a blank row between each two; where the rows would not all
// fit that way they are drawn one under the other, and every one of them is still drawn.
func TestMenuRowsSpacedWhenAllFit(t *testing.T) {
	for _, c := range []struct {
		extra, w, h int
		spaced      bool
	}{{6, 144, 45, true}, {6, 120, 38, true}, {10, 80, 24, false}, {12, 120, 38, false}} {
		got := menuSnapshot(tableMenu(t, uitheme.Default(), c.extra, c.w, c.h))
		lines := strings.Split(got, "\n")
		var rows []int
		for i, l := range lines {
			if strings.Contains(l, "/work/") {
				rows = append(rows, i)
			}
		}
		if len(rows) != 4+c.extra || strings.Contains(got, "more") {
			t.Fatalf("%dx%d with %d sessions: %d drawn\n%s", c.w, c.h, 4+c.extra, len(rows), got)
		}
		for i := 1; i < len(rows); i++ {
			if gap := rows[i] - rows[i-1]; gap != map[bool]int{true: 2, false: 1}[c.spaced] || c.spaced && lines[rows[i]-1] != "" {
				t.Errorf("%dx%d with %d sessions: rows %d apart, spaced %v\n%s", c.w, c.h, 4+c.extra, gap, c.spaced, got)
				break
			}
		}
		if c.extra == 6 && c.h == 45 {
			golden := "testdata/menu-table-spaced-144x45.golden"
			if *updateLoopsTab {
				_ = os.WriteFile(golden, []byte(got), 0o644)
			}
			if want, err := os.ReadFile(golden); err != nil || got != string(want) {
				t.Errorf("%s changed (%v):\n%s", golden, err, got)
			}
		}
	}
}
