package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"
)

func phoneMenu(t *testing.T, items []tmuxMenuItem) menuModel {
	t.Helper()
	m := newMenuModel(items, "", menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }, phone: menuPhoneAccess})
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return nm.(menuModel)
}

// ⇧P on a session row turns its phone access on and off through the command's own code, and
// the stored list changes. A refused toggle changes nothing and shows the reason.
func TestMenuTogglesPhoneAccess(t *testing.T) {
	tmuxTestServer(t, "ptln-menu-phone")
	conversation := openTagged(t, Spec{Engine: "codex", Key: "chosen", Label: "chosen", Argv: []string{"sleep", "60"}})
	unnamed := openTagged(t, Spec{Engine: "codex", Key: "new-unclaimed", Argv: []string{"sleep", "60"}})
	if _, err := tmuxShellWindow(); err != nil {
		t.Fatal(err)
	}
	shell := ""
	for _, row := range remoteSessionInventory() {
		if row["key"] == "" {
			shell = row["pane"]
		}
	}
	included := func() []string { s, _ := loadSettings(); return s.RemoteIncluded }
	items := []tmuxMenuItem{{label: "chosen", num: "0", paneID: conversation}, {label: "unnamed", num: "1", paneID: unnamed}, {label: "shell", num: "2", paneID: shell}}
	m := phoneMenu(t, append(items, tmuxCommandItems("ptln")...))

	// No phone is paired: the choice is stored all the same, and the hint says so.
	m, _ = menuPress(m, menuPhoneKey)
	if !slices.Equal(included(), []string{"codex:chosen"}) || !m.items[0].phone || m.note != "Phone access on for codex:chosen. No phone is paired yet: ptln remote pair." {
		t.Fatal(included(), m.items[0].phone, m.note)
	}
	if !strings.Contains(menuSnapshot(m), "No phone is paired yet") {
		t.Fatal("the note is not on the hint row")
	}
	remoteInputFixture(t) // a phone is paired now (and the three switches are on)
	m, _ = menuPress(m, menuPhoneKey)
	if slices.Contains(included(), "codex:chosen") || m.items[0].phone || m.note != "Phone access off for codex:chosen." {
		t.Fatal(included(), m.note)
	}
	// A shell row: turned on by its pane, which gives it a stable id, with the shell warning.
	m.sel = 2
	m, _ = menuPress(m, menuPhoneKey)
	id := remotePaneID(shell)
	if !strings.HasPrefix(id, "terminal:local-") || !slices.Contains(included(), id) || !m.items[2].phone || !strings.Contains(m.note, "Phone access on for "+id) || !strings.Contains(m.note, "everything this computer account can") {
		t.Fatal(id, included(), m.note)
	}
	m, _ = menuPress(m, menuPhoneKey)
	if slices.Contains(included(), id) || m.items[2].phone {
		t.Fatal("shell not turned off", included())
	}
	// A menu opened later draws the mark from the stored list.
	chooseRemoteAccess(t, "codex:chosen")
	reopened := []tmuxMenuItem{{paneID: conversation}, {paneID: unnamed}, {paneID: shell}}
	if menuPhoneMarks(reopened); !reopened[0].phone || reopened[1].phone || reopened[2].phone {
		t.Fatal(reopened)
	}

	// Refusals: each shows its reason and changes nothing.
	before := included()
	refused := func(name, want string) {
		t.Helper()
		m, _ = menuPress(m, menuPhoneKey)
		if !strings.Contains(m.note, want) || !strings.Contains(m.note, "ptln remote access") || !slices.Equal(included(), before) {
			t.Fatal(name, m.note, included())
		}
	}
	m.sel = 1
	refused("no stable id", "this session has no stable id yet")
	if m.items[1].phone {
		t.Fatal("a refused row was marked")
	}
	m.sel = 5 // a command row reached while Sessions is shown
	refused("not a session", "this row is not a session")
	// The row for codex:chosen was drawn off and has been turned on since (by the command, above).
	// A press does nothing but redraw it; the next press acts on what is now shown.
	m.sel = 0
	m, _ = menuPress(m, menuPhoneKey)
	if m.note != "phone access changed since this was drawn; press again" || !m.items[0].phone || !slices.Equal(included(), before) {
		t.Fatal("a press on a stale row acted", m.note, included())
	}
	inside := remoteCommandInPhonePane
	t.Cleanup(func() { remoteCommandInPhonePane = inside })
	remoteCommandInPhonePane = func() bool { return true }
	refused("the command's own refusal", "running inside a pane the phone can use")
	if !m.items[0].phone {
		t.Fatal("a refused toggle changed the row")
	}
	// On Commands the key is not this one's: p there still opens phone setup, and ⇧P does nothing.
	m, _ = menuPress(m, "tab")
	m, _ = menuPress(m, menuPhoneKey)
	if m.note != "" || !slices.Equal(included(), before) {
		t.Fatal("⇧P acted on the Commands tab", m.note)
	}
}

// One row on and one off at every popup size: the mark sits in the row's own blank cell, so
// the two rows line up, and it is a shape the plain-text golden shows.
func TestMenuPhoneGolden(t *testing.T) {
	motionEnv(t)
	for _, size := range [][2]int{{144, 45}, {120, 38}, {80, 24}, {60, 20}} {
		t.Setenv("HOME", t.TempDir())
		items := []tmuxMenuItem{
			{label: "acme api", key: "1", num: "1", paneID: "%1", status: "waiting", phone: true},
			{label: "acme web", key: "2", num: "2", paneID: "%2", status: "active"},
		}
		m := newMenuModel(append(items, tmuxCommandItems("ptln")...), "%2", menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }})
		nm, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		got := menuSnapshot(nm.(menuModel))
		golden := fmt.Sprintf("testdata/menu-phone-%dx%d.golden", size[0], size[1])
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
		var on, off string
		for _, line := range strings.Split(got, "\n") {
			if strings.Contains(line, "acme api") {
				on = line
			}
			if strings.Contains(line, "acme web") {
				off = line
			}
		}
		if !strings.Contains(on, "☎1 ") || strings.Contains(off, "☎") || runewidth.StringWidth(on[:strings.Index(on, "1 ")]) != runewidth.StringWidth(off[:strings.Index(off, "2 ")]) || strings.Index(on, "acme api")-strings.Index(on, "1 ") != strings.Index(off, "acme web")-strings.Index(off, "2 ") {
			t.Errorf("%dx%d: rows do not line up:\n%s\n%s", size[0], size[1], on, off)
		}
		if !strings.Contains(got, "⇧P phone") {
			t.Errorf("%dx%d: the hint does not name the key", size[0], size[1])
		}
	}
}

// With a phone paired and nothing turned on, the computer says once, in the notice window, that
// sessions are now turned on from the menu; the listing says it for as long as it is true.
func TestPhoneAccessUpgradeNoticeShownOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-menu-notice-unused")
	notices := func() (texts []string) {
		for _, f := range pendingNotices() {
			b, _ := os.ReadFile(f)
			texts = append(texts, strings.TrimSpace(string(b)))
		}
		return texts
	}
	var listed bytes.Buffer
	remoteAccessUpgradeNotice()
	if err := remoteAccess(nil, &listed); err != nil || len(notices()) != 0 || strings.Contains(listed.String(), "ctrl-") {
		t.Fatal("shown with no phone paired", notices(), listed.String(), err)
	}
	if err := os.MkdirAll(relayDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(relayDir(), "phones.json"), []byte(`[{"id":"11223344556677889900112233445566"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	remoteAccessUpgradeNotice()
	got := notices()
	if len(got) != 1 || !strings.Contains(got[0], "ctrl-\\ menu press ⇧P") || !strings.Contains(got[0], "ptln remote access on <session>") {
		t.Fatal(got)
	}
	listed.Reset()
	if err := remoteAccess(nil, &listed); err != nil || !strings.HasSuffix(listed.String(), remoteAccessUpgradeText+"\n") {
		t.Fatal(listed.String(), err)
	}
	// Read and closed by the person, it is not queued again; nothing was turned on for them.
	for _, f := range pendingNotices() {
		_ = os.Remove(f)
	}
	remoteAccessUpgradeNotice()
	if s, _ := loadSettings(); len(notices()) != 0 || len(s.RemoteIncluded) != 0 {
		t.Fatal("shown again, or something was included", notices(), s.RemoteIncluded)
	}
	// Once something is chosen the listing stops saying it.
	chooseRemoteAccess(t, "chat")
	listed.Reset()
	if err := remoteAccess(nil, &listed); err != nil || strings.Contains(listed.String(), "ctrl-") {
		t.Fatal(listed.String(), err)
	}
}

// A shell with an engine someone started in it by hand has two grants: the conversation's and the
// shell's. The mark and the toggle read the same answer: ☎ when either is on, a press on ☎
// turns off whatever is on and never turns anything on, and a press on a row without it turns
// on the conversation and says so.
func TestMenuPhoneRowWithAnEngineInAShell(t *testing.T) {
	tmuxTestServer(t, "ptln-menu-detected")
	remoteInputFixture(t)
	pane := openTagged(t, Spec{Key: "terminal:detected", Argv: []string{"bash"}})
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSpace(string(out))
	previous := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = previous })
	processes := parseAgentProcesses(root + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + root + " 2 2 Sun Nov 1 12:00:01 2026 claude\n")
	conversation := "claude:11111111-1111-1111-1111-111111111111"
	processes[1].argv = []string{"claude", "--resume", strings.TrimPrefix(conversation, "claude:")}
	readAgentProcesses = func(string) ([]agentProcess, error) { return processes, nil }
	sessions := func() (ids []string) {
		s, _ := loadSettings()
		for _, id := range s.RemoteIncluded {
			if remoteAccessID.MatchString(id) {
				ids = append(ids, id)
			}
		}
		return ids
	}
	drawn := func() menuModel {
		items := []tmuxMenuItem{{label: "shell", num: "0", paneID: pane}}
		menuPhoneMarks(items)
		return phoneMenu(t, items)
	}
	for _, on := range [][]string{{"terminal:detected"}, {conversation}, {conversation, "terminal:detected"}} {
		if err := updateRemoteInclusions(func(ids []string) []string { return append([]string{"chat", "loops", "jobs"}, on...) }); err != nil {
			t.Fatal(err)
		}
		m := drawn()
		if !m.items[0].phone {
			t.Fatal("no ☎ with", on, "on")
		}
		m, _ = menuPress(m, menuPhoneKey)
		if len(sessions()) != 0 || m.items[0].phone || strings.Contains(m.note, "Phone access on") {
			t.Fatal("a press on ☎ with", on, "left", sessions(), m.note)
		}
		for _, id := range on {
			if !strings.Contains(m.note, "Phone access off for "+id+".") {
				t.Fatal(m.note)
			}
		}
		if remotePaneAccess(pane) == nil {
			t.Fatal("the phone can still reach the row")
		}
	}
	// Nothing on: no ☎, and a press turns on the conversation, named on the note line.
	m := drawn()
	if m.items[0].phone {
		t.Fatal("☎ with nothing on")
	}
	m, _ = menuPress(m, menuPhoneKey)
	if !slices.Equal(sessions(), []string{conversation}) || !m.items[0].phone || m.note != "Phone access on for "+conversation+"." {
		t.Fatal(sessions(), m.note)
	}
	// The shell is turned on behind the menu's back and the conversation off: the row still shows
	// ☎ and is still on, so the press turns the shell off. It does not turn the conversation on.
	if err := updateRemoteInclusions(func([]string) []string { return []string{"terminal:detected"} }); err != nil {
		t.Fatal(err)
	}
	m, _ = menuPress(m, menuPhoneKey)
	if len(sessions()) != 0 || strings.Contains(m.note, "Phone access on") {
		t.Fatal(sessions(), m.note)
	}
}
