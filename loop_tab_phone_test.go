package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// phoneTab is the sample board with ⇧P wired to the real switch, in a scratch home.
func phoneTab(t *testing.T) tabModel {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	m, _ := fakeTab(t)
	m.act.phone = tabPhoneStore()
	m.motion.prefs = motionPrefs{}
	return m
}

func tabPlain(m tabModel) string { return ansix.Strip(m.View().Content) }

// ⇧P on the board turns the "loops" switch on and off through the command's own code: the stored
// list changes, the heading shows ☎ while it is on and the key line says what happened.
func TestLoopTabPhoneToggles(t *testing.T) {
	m := phoneTab(t)
	included := func() []string { s, _ := loadSettings(); return s.RemoteIncluded }
	heading := func(m tabModel) string {
		for _, line := range strings.Split(tabPlain(m), "\n") {
			if strings.Contains(line, "Board") && strings.Contains(line, "Contractors") {
				return line
			}
		}
		return ""
	}
	if strings.Contains(heading(m), "☎") || !strings.Contains(tabPlain(m), "⇧P phone") {
		t.Fatalf("off: no mark, and the key is listed:\n%s", tabPlain(m))
	}
	m = tabKey(m, menuPhoneKey)
	if !m.phone || !slices.Equal(included(), []string{"loops"}) || !strings.Contains(heading(m), "Contractors 0  ☎") {
		t.Fatal(m.phone, included(), heading(m))
	}
	if !strings.Contains(tabPlain(m), "Phone access on for loops. No phone is paired yet: ptln remote pair.") {
		t.Fatalf("the key line does not say what happened:\n%s", tabPlain(m))
	}
	m = tabKey(m, "down") // any other key clears the line
	if strings.Contains(tabPlain(m), "Phone access on") {
		t.Fatal("the note stayed")
	}
	m = tabKey(m, menuPhoneKey)
	if m.phone || len(included()) != 0 || strings.Contains(heading(m), "☎") {
		t.Fatal(m.phone, included())
	}
	// The board reads the switch with its cards: turned on by the command, the mark follows.
	chooseRemoteAccess(t, "loops")
	nm, _ := m.Update(tabTick{})
	if m = nm.(tabModel); !m.phone {
		t.Fatal("the refresh did not read the switch")
	}
	// Plain text where the terminal cannot draw ☎, as on a session row.
	m.motion.prefs.ASCII = true
	if h := heading(m); strings.Contains(h, "☎") || !strings.Contains(h, "Contractors 0  p") {
		t.Fatalf("ascii mark: %q", h)
	}
}

// What the screen showed decides the direction; when it is stale the press only redraws. A
// phone-enabled pane is refused by the command, and nothing changes.
func TestLoopTabPhoneRefusals(t *testing.T) {
	m := phoneTab(t)
	included := func() []string { s, _ := loadSettings(); return s.RemoteIncluded }
	chooseRemoteAccess(t, "loops") // since the board was drawn off
	m = tabKey(m, menuPhoneKey)
	if !m.phone || !slices.Equal(included(), []string{"loops"}) || !strings.Contains(tabPlain(m), "phone access changed since this was drawn; press again") {
		t.Fatal(m.phone, included(), m.deleteNote)
	}
	inside := remoteCommandInPhonePane
	t.Cleanup(func() { remoteCommandInPhonePane = inside })
	remoteCommandInPhonePane = func() bool { return true }
	m = tabKey(m, menuPhoneKey)
	if !m.phone || !slices.Equal(included(), []string{"loops"}) || !strings.Contains(m.deleteNote, "running inside a pane the phone can use") {
		t.Fatal(m.phone, included(), m.deleteNote)
	}
}

// Where P is text or the board is not showing, ⇧P does nothing to the switch: the search line
// takes it as a letter, and an open card and the Contractors tab do not offer it.
func TestLoopTabPhoneOnlyOnTheBoard(t *testing.T) {
	m := phoneTab(t)
	m = tabKey(tabKey(m, "/"), menuPhoneKey)
	if m.search != "P" || m.phone {
		t.Fatalf("search %q, phone %v", m.search, m.phone)
	}
	m = tabKey(m, "esc")
	m = tabKey(m, "esc") // clears the search
	m.detail = true
	m = tabKey(m, menuPhoneKey)
	m.detail = false
	m.contractors = true
	m = tabKey(m, menuPhoneKey)
	if s, _ := loadSettings(); len(s.RemoteIncluded) != 0 || m.phone {
		t.Fatal("⇧P acted off the board", s.RemoteIncluded)
	}
}

// The board with the switch on, at a launcher size: ☎ beside Board · Contractors.
func TestLoopTabPhoneGolden(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useTheme(t, "Midnight")
	m, _ := fakeTab(t)
	m.motion.prefs = motionPrefs{}
	m.phone = true
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
	got := gateANSI.ReplaceAllString(nm.(tabModel).View().Content, "")
	got = launcherGoldenClock.ReplaceAllStringFunc(got, func(s string) string { return strings.Repeat("·", len([]rune(s))) })
	golden := "testdata/loops-phone-on-120x38.golden"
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
	if !strings.Contains(got, "Contractors 0  ☎") || !strings.Contains(got, "⇧P phone") {
		t.Error("the golden has no mark beside the heading, or no key")
	}
}
