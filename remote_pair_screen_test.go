package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"
)

// pairScreenModel puts item on the pairing screen the way the popup does (a request arriving), on a
// clock the test moves.
func pairScreenModel(m gateModel, item *remoteGateItem) (gateModel, *time.Time) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	m.clock = func() time.Time { return now }
	nm, _ := m.Update(remotePairRequest{item})
	return nm.(gateModel), &now
}

func pairTestItem(name string, calls, refused *int) *remoteGateItem {
	key := make([]byte, 32)
	p := remotePhone{ID: strings.Repeat("12", 16), Name: name, Static: key, Fingerprint: phoneFingerprint(key)}
	return &remoteGateItem{Phone: p, Pair: true, Decide: func() error { *calls++; return nil }, Refuse: func() { *refused++ }}
}

func TestPairingIsCompareAndPressEnter(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	act := gateActions{list: func() []*loopRun { return nil }, allowed: func() error { return nil }, code: func() string { return "4242" }, tab: func(*loopRun) string { return "" }}
	var calls, refused int
	m, now := pairScreenModel(newGateModel(act), pairTestItem("Test phone", &calls, &refused))

	// One screen: the name, the question, the code large, the button, esc. No typed code.
	view := plain(m)
	for _, want := range []string{"Test phone", "Does your phone show this code?", "Enter: they match, pair this phone", "Esc: they do not match", "┏", strings.Split(bigDigits(phonePairCode(make([]byte, 32))), "\n")[0]} {
		if !strings.Contains(view, want) {
			t.Fatalf("the pairing screen lacks %q:\n%s", want, view)
		}
	}
	for _, not := range []string{"type this code", "typed", "800", "wait"} {
		if strings.Contains(view, not) {
			t.Fatalf("the pairing screen says %q:\n%s", not, view)
		}
	}

	// Enter inside the delay does not pair; neither do digits or other keys, before or after it.
	m = gateKeys(m, "enter")
	*now = now.Add(pairEnterDelay - time.Millisecond)
	m = gateKeys(m, "enter")
	*now = now.Add(time.Millisecond)
	m = gateKeys(m, "4", "2", "4", "2", "p", "y", "a", "r", "q", " ")
	if calls != 0 || refused != 0 || m.mode != gateSummary {
		t.Fatalf("paired or refused without Enter after the delay: calls=%d refused=%d mode=%d", calls, refused, m.mode)
	}
	m = gateKeys(m, "enter")
	if calls != 1 || m.mode != gateDone || !strings.Contains(m.result, "paired") {
		t.Fatalf("Enter after the delay did not pair: calls=%d %q", calls, m.result)
	}
	// Single use: the attempt is spent, and further Enters decide nothing.
	if gateKeys(m, "enter", "enter"); calls != 1 {
		t.Fatal("one attempt paired twice")
	}

	// Esc refuses.
	calls, refused = 0, 0
	m, now = pairScreenModel(newGateModel(act), pairTestItem("Test phone", &calls, &refused))
	*now = now.Add(time.Second)
	nm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if calls != 0 || refused != 1 || cmd == nil || !strings.Contains(nm.(gateModel).result, "refused") {
		t.Fatalf("esc did not refuse: calls=%d refused=%d", calls, refused)
	}

	// Two attempts whose digits are the same (same key here): Enter approves the one on screen, and
	// the second arriving restarts the delay.
	var firstCalls, secondCalls, none int
	first, second := pairTestItem("First", &firstCalls, &none), pairTestItem("Second", &secondCalls, &none)
	if phonePairCode(first.Phone.Static) != phonePairCode(second.Phone.Static) {
		t.Fatal("fixture: the two attempts must show the same digits")
	}
	m, now = pairScreenModel(newGateModel(act), first)
	*now = now.Add(time.Second) // the first attempt's delay is over
	nm, _ = m.Update(remotePairRequest{second})
	m = gateKeys(nm.(gateModel), "enter")
	if firstCalls != 0 || secondCalls != 0 {
		t.Fatal("Enter straight after a new request paired", firstCalls, secondCalls)
	}
	if !strings.Contains(plain(m), "Second") {
		t.Fatal("the new attempt is not the one on screen")
	}
	*now = now.Add(pairEnterDelay)
	if gateKeys(m, "enter"); firstCalls != 0 || secondCalls != 1 {
		t.Fatal("Enter did not approve the attempt on screen, and only it", firstCalls, secondCalls)
	}

	// A pairing row that was never drawn as a request's screen cannot be approved.
	calls = 0
	stray := newGateModel(gateActions{list: func() []*loopRun { return []*loopRun{phoneGateRun(pairTestItem("Stray", &calls, &none))} }, allowed: act.allowed, code: act.code, tab: act.tab})
	if gateKeys(stray, "enter"); calls != 0 {
		t.Fatal("a pairing that is not the attempt on screen was approved")
	}
}

// The pairing screen at the sizes the other popups are checked at. At 80 columns and wider the
// button and esc sit side by side, each whole on one line.
func TestPairingScreenGolden(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useTheme(t, "Midnight")
	var n int
	for _, size := range [][2]int{{120, 38}, {80, 24}, {60, 20}} {
		m := newGateModel(gateActions{list: func() []*loopRun { return nil }, allowed: func() error { return nil }, code: func() string { return "4242" }, tab: func(*loopRun) string { return "" }})
		nm, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m, _ = pairScreenModel(nm.(gateModel), pairTestItem("Test phone", &n, &n))
		raw := m.View().Content
		lines := strings.Split(raw, "\n")
		if len(lines) > size[1] {
			t.Fatalf("%dx%d: %d rows", size[0], size[1], len(lines))
		}
		for _, line := range lines {
			if ansix.StringWidth(line) > size[0] {
				t.Fatalf("%dx%d: a row is too wide", size[0], size[1])
			}
		}
		got := gateANSI.ReplaceAllString(raw, "")
		if size[0] >= 80 && !strings.Contains(got, "┃ Enter: they match, pair this phone ┃  Esc: they do not match") {
			t.Errorf("%dx%d: the button and esc are not whole on one row:\n%s", size[0], size[1], got)
		}
		golden := fmt.Sprintf("testdata/pair-phone-%dx%d.golden", size[0], size[1])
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
