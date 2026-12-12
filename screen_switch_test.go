package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// screenKeyMsg is a typed character as the terminal reports it.
func screenKeyMsg(k string) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

// screenFixtures is each of the screens' models with nothing focused but its list.
func screenFixtures(t *testing.T) map[screenID]tea.Model {
	t.Helper()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	items := append([]tmuxMenuItem{{label: "Build CSV export", key: "1", num: "1", paneID: "%1"}}, tmuxCommandItems("ptln")...)
	a := &aiMenu{all: []aiSession{{ID: "s1", Tool: "claude", Cwd: "/projects/alpha", Title: "Export", LastActive: now}}, meta: map[string]sessMeta{}, w: 80, h: 24, now: func() time.Time { return now }}
	a.collapsed = map[string]bool{"/projects/alpha": false}
	a.applyFilter()
	a.cursor = 1
	rows := []tabRow{{Section: tabNeedsYou, RunID: "a1b2c3", Repo: "alpha", Title: "CSV export", State: loopAwaiting}}
	jobs, _, _ := jobsTabFixture(t)
	return map[screenID]tea.Model{
		screenSessions:   newMenuModel(items, "%1", menuActions{rename: func(tmuxMenuItem, string) error { return nil }}),
		screenAll:        launcherPopup{menu: a},
		screenJobs:       jobs,
		screenLoops:      newTabModel(tabActions{rows: func(time.Time) []tabRow { return rows }, now: func() time.Time { return now }}),
		screenUsage:      newUsageScreenModel(usageScreenActions{read: func(bool) (usageScreenData, error) { return usageScreenData{complete: true}, nil }, now: func() time.Time { return now }}),
		screenBoundaries: newMenuModel(items, "%1", menuActions{}).withBoundaries((&fakeBound{groups: fixGroups()}).acts()).openHome(),
	}
}

// screenAsked is the screen a model's chrome asks for.
func screenAsked(t *testing.T, m tea.Model) screenID {
	t.Helper()
	switch m := m.(type) {
	case menuModel:
		return m.chrome.to
	case launcherPopup:
		return m.chrome.to
	case jobsTabModel:
		return m.chrome.to
	case tabModel:
		return m.chrome.to
	case usageScreenModel:
		return m.chrome.to
	}
	t.Fatalf("not a screen: %T", m)
	return ""
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// Every screen reaches every other one with that screen's key, and its own key does nothing.
func TestScreenSwitchKeysReachEveryScreen(t *testing.T) {
	for _, from := range screenOrder {
		for _, to := range screenOrder {
			m := screenFixtures(t)[from]
			next, cmd := m.Update(screenKeyMsg(string(to)))
			asked := screenAsked(t, next)
			if from == to {
				if asked != "" || isQuit(cmd) {
					t.Errorf("%s on %s: asked for %q, quit %v; its own key does nothing", to, from, asked, isQuit(cmd))
				}
				continue
			}
			if asked != to || !isQuit(cmd) {
				t.Errorf("%s on %s: asked for %q, quit %v", to, from, asked, isQuit(cmd))
			}
		}
	}
}

// A screen run on its own (ptln loop tab in a terminal) has nobody to open another screen.
func TestScreenSwitchKeysNeedTheWindow(t *testing.T) {
	c := screenChrome{solo: true}
	if quit, taken := c.switchKey(screenJobs, "L"); quit || taken || c.to != "" {
		t.Fatalf("a solo screen switched: quit %v taken %v to %q", quit, taken, c.to)
	}
	c = screenChrome{}
	for _, key := range []string{"s", "o", "j", "l", "x", "enter", "SO", ""} {
		if quit, taken := c.switchKey(screenJobs, key); quit || taken {
			t.Errorf("%q was taken as a switch key", key)
		}
	}
}

// While text is being typed, S O J L U are text: nothing switches and the letters land in the field.
func TestScreenSwitchKeysAreTextInAnInput(t *testing.T) {
	typed := func(t *testing.T, m tea.Model) tea.Model {
		t.Helper()
		for _, k := range screenOrder {
			next, cmd := m.Update(screenKeyMsg(string(k)))
			if screenAsked(t, next) != "" || isQuit(cmd) {
				t.Fatalf("%s switched screens while typing", k)
			}
			m = next
		}
		return m
	}
	t.Run("menu search", func(t *testing.T) {
		m := screenFixtures(t)[screenSessions].(menuModel)
		next, _ := m.Update(screenKeyMsg("/"))
		if got := typed(t, next).(menuModel).filter; got != "SOJLUD" {
			t.Fatalf("search holds %q", got)
		}
	})
	t.Run("menu rename", func(t *testing.T) {
		m := screenFixtures(t)[screenSessions].(menuModel)
		next, _ := m.Update(screenKeyMsg("r"))
		m = next.(menuModel)
		if !m.renaming {
			t.Fatal("r did not open the rename box")
		}
		m.renameBuf = ""
		if got := typed(t, m).(menuModel).renameBuf; got != "SOJLUD" {
			t.Fatalf("rename holds %q", got)
		}
	})
	t.Run("all sessions search", func(t *testing.T) {
		m := screenFixtures(t)[screenAll].(launcherPopup)
		next, _ := m.Update(screenKeyMsg("/"))
		if got := typed(t, next).(launcherPopup).menu.query; got != "SOJLUD" {
			t.Fatalf("search holds %q", got)
		}
	})
	t.Run("all sessions rename", func(t *testing.T) {
		m := screenFixtures(t)[screenAll].(launcherPopup)
		next, _ := m.Update(screenKeyMsg("r"))
		if got := typed(t, next).(launcherPopup).menu.renameBuf; got != "SOJLUD" {
			t.Fatalf("rename holds %q", got)
		}
	})
	t.Run("all sessions custom flags", func(t *testing.T) {
		m := screenFixtures(t)[screenAll].(launcherPopup)
		m.menu.picking, m.menu.pickModes = true, permissionModes("claude")
		m.menu.pickCustom = true
		if got := typed(t, m).(launcherPopup).menu.pickText; got != "SOJLUD" {
			t.Fatalf("custom flags hold %q", got)
		}
	})
	t.Run("all sessions delete confirmation", func(t *testing.T) {
		m := screenFixtures(t)[screenAll].(launcherPopup)
		cp := *m.menu.selected()
		m.menu.confirmDelete = &cp
		next, cmd := m.Update(screenKeyMsg("J"))
		if screenAsked(t, next) != "" || isQuit(cmd) {
			t.Fatal("J switched screens from the delete confirmation")
		}
	})
	t.Run("jobs form", func(t *testing.T) {
		m := screenFixtures(t)[screenJobs].(jobsTabModel)
		m.modal, m.form = "form", jobsTabForm{}
		if got := typed(t, m).(jobsTabModel).form.values[0]; got != "SOJLUD" {
			t.Fatalf("form field holds %q", got)
		}
	})
	t.Run("jobs confirmation", func(t *testing.T) {
		m := screenFixtures(t)[screenJobs].(jobsTabModel)
		m.modal = "delete"
		typed(t, m)
	})
	t.Run("jobs feedback note", func(t *testing.T) {
		m := screenFixtures(t)[screenJobs].(jobsTabModel)
		m.screen, m.detail.mode = 3, "note"
		if got := typed(t, m).(jobsTabModel).detail.note; got != "SOJLUD" {
			t.Fatalf("note holds %q", got)
		}
	})
	t.Run("loops search", func(t *testing.T) {
		m := screenFixtures(t)[screenLoops].(tabModel)
		next, _ := m.Update(screenKeyMsg("/"))
		if got := typed(t, next).(tabModel).search; got != "SOJLUD" {
			t.Fatalf("search holds %q", got)
		}
	})
	t.Run("loops editor", func(t *testing.T) {
		m := screenFixtures(t)[screenLoops].(tabModel)
		m.editor = newTabLoopEditor(loopEditView{Config: &loopConfig{}})
		typed(t, m)
	})
}

// The sub-views that take no text switch too.
func TestScreenSwitchKeysWorkInSubViews(t *testing.T) {
	loops := screenFixtures(t)[screenLoops].(tabModel)
	loops.contractors = true
	if next, cmd := loops.Update(screenKeyMsg("J")); screenAsked(t, next) != screenJobs || !isQuit(cmd) {
		t.Error("J did nothing on the Contractors tab")
	}
	loops.contractors, loops.detail = false, true
	if next, cmd := loops.Update(screenKeyMsg("S")); screenAsked(t, next) != screenSessions || !isQuit(cmd) {
		t.Error("S did nothing on an open card")
	}
	jobs := screenFixtures(t)[screenJobs].(jobsTabModel)
	for _, tab := range []string{"2", "3"} {
		next, _ := jobs.Update(screenKeyMsg(tab))
		if next, cmd := next.Update(screenKeyMsg("L")); screenAsked(t, next) != screenLoops || !isQuit(cmd) {
			t.Errorf("L did nothing on Jobs tab %s", tab)
		}
	}
	menu := screenFixtures(t)[screenSessions].(menuModel)
	next, _ := menu.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if next, cmd := next.Update(screenKeyMsg("O")); screenAsked(t, next) != screenAll || !isQuit(cmd) {
		t.Error("O did nothing on the Commands tab")
	}
	all := screenFixtures(t)[screenAll].(launcherPopup)
	all.menu.focusR = true
	if next, cmd := all.Update(screenKeyMsg("L")); screenAsked(t, next) != screenLoops || !isQuit(cmd) {
		t.Error("L did nothing with the detail pane focused")
	}
}

// Leaving the menu for another screen returns to the pane it opened on, as esc does.
func TestMenuSwitchGoesBackFirst(t *testing.T) {
	back := ""
	items := append([]tmuxMenuItem{{label: "one", num: "1", paneID: "%1"}, {label: "two", num: "2", paneID: "%2"}}, tmuxCommandItems("ptln")...)
	m := newMenuModel(items, "%1", menuActions{goBack: func(id string) { back = id }})
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	next, _ = next.Update(screenKeyMsg("J"))
	mm := next.(menuModel)
	if mm.after == nil {
		t.Fatal("nothing runs after the menu closes")
	}
	if err := mm.after(); err != nil || back != "%1" {
		t.Fatalf("went back to %q (%v), want the origin %%1", back, err)
	}
}

// The opener opens what each screen asked for, at one size, and stops when one asks for nothing.
func TestRunScreensFollowsRequests(t *testing.T) {
	log := fixtureFake(t)
	t.Setenv("SCREEN_SWITCHES", "J L O S")
	if err := runScreens(screenSessions); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	var opened, sizes []string
	size := regexp.MustCompile(`-w \d+ -h \d+`)
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(line, "display-popup") {
			continue
		}
		if !strings.Contains(line, "-e "+screenSwitchEnv+"=") {
			t.Errorf("opened without a way to ask for a screen: %s", line)
		}
		sizes = append(sizes, size.FindString(line))
		for _, part := range []string{"tmux --menu-tui", "tmux --launcher-tui", "jobs tab", "loop tab"} {
			if strings.HasSuffix(line, part) {
				opened = append(opened, part)
			}
		}
	}
	want := []string{"tmux --menu-tui", "jobs tab", "loop tab", "tmux --launcher-tui", "tmux --menu-tui"}
	if strings.Join(opened, ",") != strings.Join(want, ",") {
		t.Fatalf("opened %v, want %v\n%s", opened, want, b)
	}
	for _, s := range sizes {
		if s == "" || s != sizes[0] {
			t.Fatalf("the screens opened at different sizes: %v", sizes)
		}
	}
}

// A screen's request reaches its opener through the file the opener named.
func TestScreenChromeLeavesItsRequest(t *testing.T) {
	path := t.TempDir() + "/request"
	t.Setenv(screenSwitchEnv, path)
	c := screenChromeHere()
	if c.solo {
		t.Fatal("a screen with an opener is not solo")
	}
	if err := c.leave(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a screen that asked for nothing wrote a request")
	}
	c.switchKey(screenSessions, "L")
	if err := c.leave(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "L" {
		t.Fatalf("request is %q", b)
	}
}
