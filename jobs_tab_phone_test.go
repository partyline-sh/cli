package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// jobsPhonePress presses ⇧P and runs what it starts, as the program would.
func jobsPhonePress(t *testing.T, m jobsTabModel) jobsTabModel {
	t.Helper()
	m, cmd := jobsTabKey(m, menuPhoneKey)
	if cmd == nil {
		t.Fatal("⇧P started nothing")
	}
	done, ok := cmd().(jobsPhoneDone)
	if !ok {
		t.Fatal("⇧P started something else")
	}
	nm, _ := m.Update(done)
	return nm.(jobsTabModel)
}

// ⇧P on Jobs turns the "jobs" switch on and off through the command's own code: the stored list
// changes, the tab strip shows ☎ while it is on, and the line says what happened.
func TestJobsTabPhoneToggles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	included := func() []string { s, _ := loadSettings(); return s.RemoteIncluded }
	m := jobsOverviewFixture()
	m.ascii = false
	plain := func() string { return ansix.Strip(m.View().Content) }
	if strings.Contains(plain(), "3 Runs  ☎") || !strings.Contains(plain(), "⇧P phone") {
		t.Fatalf("off: no mark, and the key is listed:\n%s", plain())
	}
	m = jobsPhonePress(t, m)
	if !m.phone || !slices.Equal(included(), []string{"jobs"}) || !strings.Contains(plain(), "3 Runs  ☎") || !strings.Contains(plain(), "Phone access on for jobs. No phone is paired yet") {
		t.Fatalf("%v %v\n%s", m.phone, included(), plain())
	}
	m = jobsPhonePress(t, m)
	if m.phone || len(included()) != 0 || strings.Contains(plain(), "3 Runs  ☎") {
		t.Fatal(m.phone, included())
	}
	// Stale: turned on by the command since the strip was drawn off. The press only redraws.
	chooseRemoteAccess(t, "jobs")
	m = jobsPhonePress(t, m)
	if !m.phone || !slices.Equal(included(), []string{"jobs"}) || m.notice != "phone access changed since this was drawn; press again" {
		t.Fatal(m.phone, included(), m.notice)
	}
	// A phone-enabled pane is refused by the command; nothing changes.
	inside := remoteCommandInPhonePane
	t.Cleanup(func() { remoteCommandInPhonePane = inside })
	remoteCommandInPhonePane = func() bool { return true }
	m = jobsPhonePress(t, m)
	if !m.phone || !slices.Equal(included(), []string{"jobs"}) || !strings.Contains(m.notice, "running inside a pane the phone can use") {
		t.Fatal(m.phone, included(), m.notice)
	}
	// Plain text where the terminal cannot draw ☎.
	m.ascii = true
	if !strings.Contains(plain(), "3 Runs  p") {
		t.Fatalf("ascii mark:\n%s", plain())
	}
}

// Every load reads the switch, whatever view it is for.
func TestJobsTabPhoneLoads(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, _, _ := jobsTabFixture(t)
	if m.phone {
		t.Fatal("on before anything turned it on")
	}
	chooseRemoteAccess(t, "jobs")
	if m = jobsTabLoad(t, m, m.load()); !m.phone {
		t.Fatal("the load did not read the switch")
	}
}

// Where P is text, ⇧P does nothing to the switch: a feedback note and a form take it as a letter.
func TestJobsTabPhoneNotInTextFields(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	count := 0
	toggle := jobsPhoneToggle
	t.Cleanup(func() { jobsPhoneToggle = toggle })
	jobsPhoneToggle = func(drawn bool) (bool, string) { count++; return !drawn, "" }
	m := jobsOverviewFixture()
	m.screen, m.detail.mode = 3, "note"
	m, cmd := jobsTabKey(m, menuPhoneKey)
	if cmd != nil {
		if _, ok := cmd().(jobsPhoneDone); ok {
			t.Fatal("⇧P toggled while a note was typed")
		}
	}
	if m.detail.note != "P" {
		t.Fatalf("the note is %q", m.detail.note)
	}
	m = jobsOverviewFixture()
	m.modal, m.form = "form", jobsTabForm{field: 2}
	if m, cmd = jobsTabKey(m, menuPhoneKey); cmd != nil {
		if _, ok := cmd().(jobsPhoneDone); ok {
			t.Fatal("⇧P toggled while a form was open")
		}
	}
	if count != 0 || m.phone {
		t.Fatal("toggled", count)
	}
}

// The Jobs overview with the switch on, at a launcher size.
func TestJobsTabPhoneGolden(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := jobsOverviewFixture()
	m.ascii, m.phone = false, true
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
	got := ansix.Strip(nm.(jobsTabModel).View().Content)
	golden := "testdata/jobs-phone-on-120x38.golden"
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
	if !strings.Contains(got, "3 Runs  ☎") || !strings.Contains(got, "⇧P phone") {
		t.Error("the golden has no mark beside the tabs, or no key")
	}
}
