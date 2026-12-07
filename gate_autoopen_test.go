package main

import (
	tea "charm.land/bubbletea/v2"
	"os"
	"strconv"
	"testing"
	"time"
)

// The watcher opens the popup on the one idle client when something waits; not while the person
// types, not while one is open, not again for the same items after esc, and not with two clients.
// A popup tmux dropped (no gate.pid appeared) is tried again on the next tick.
func TestGateAutoOpen(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now()
	r := waitingRun(t, loopAwaiting)
	waiting := []*loopRun{r}
	clients := []gateClient{{Name: "/dev/ttys004", Activity: now.Add(-10 * time.Second)}}
	var opened []string
	o := &gateOpener{
		waiting: func() []*loopRun { return waiting },
		clients: func() ([]gateClient, error) { return clients, nil },
		open:    func(c gateClient) error { opened = append(opened, c.Name); return nil },
	}
	if !o.tick(now) || len(opened) != 1 || opened[0] != "/dev/ttys004" {
		t.Fatalf("idle client with a waiting run: opened %v", opened)
	}
	// tmux dropped it: no gate.pid, so the next tick tries again.
	if !o.tick(now) || len(opened) != 2 {
		t.Errorf("a dropped popup was not retried: %v", opened)
	}
	// One is open now.
	_ = os.WriteFile(gatePIDPath(), []byte(strconv.Itoa(os.Getpid())), 0o600)
	if o.tick(now) {
		t.Error("opened a second popup while one is open")
	}
	_ = os.Remove(gatePIDPath())
	// The person is typing.
	clients[0].Activity = now.Add(-time.Second)
	if o.tick(now) {
		t.Error("opened while the client was active")
	}
	clients[0].Activity = now.Add(-10 * time.Second)
	// esc snoozes these items; a new item opens it at once.
	gateSnooze(waiting)
	// The production snooze stamps its own clock after fixture setup. Check
	// expiry from that point, rather than the older pre-fixture timestamp.
	now = time.Now()
	if o.tick(now) {
		t.Error("opened again for snoozed items")
	}
	if !o.tick(now.Add(gateSnoozeFor + time.Second)) {
		t.Error("still snoozed after the snooze ran out")
	}
	waiting = append(waiting, waitingRun(t, loopAwaitYou))
	if !o.tick(now) {
		t.Error("a new item did not open it through the snooze")
	}
	// Two clients: the gate would refuse, so it does not open.
	clients = append(clients, gateClient{Name: "/dev/ttys005", Activity: now.Add(-time.Minute)})
	if o.tick(now) {
		t.Error("opened with two clients attached")
	}
	// Nothing waiting.
	clients, waiting = clients[:1], nil
	if o.tick(now) {
		t.Error("opened with nothing waiting")
	}
	if got := gatePopupOn(gateClient{Name: "/dev/ttys004", Width: 80, Height: 24}, "ptln"); got[0] != "display-popup" || got[1] != "-c" || got[2] != "/dev/ttys004" || got[len(got)-2] != "gate" || got[len(got)-1] != "--auto" {
		t.Errorf("popup command: %q", got)
	}
	// The popup fits its client: tmux refuses one taller or wider and shows nothing.
	for _, c := range []struct{ cols, rows, w, h int }{{200, 60, 96, 30}, {80, 24, 78, 22}, {0, 0, 96, 30}, {10, 5, 8, 3}} {
		if w, h := gatePopupSize(c.cols, c.rows); w != c.w || h != c.h {
			t.Errorf("%dx%d client: popup %dx%d, want %dx%d", c.cols, c.rows, w, h, c.w, c.h)
		}
	}
}

// Loops that decide for themselves wait on nobody; only when the person chose to be asked is a
// waiting run a question for them.
func TestLoopRunsForPerson(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_ = saveSettings(loopSettings{AskMe: true})
	waitingRun(t, loopAwaiting)
	if len(loopRunsForPerson()) != 1 {
		t.Fatal("ask me: a waiting run was not shown")
	}
	_ = saveSettings(loopSettings{})
	if len(loopRunsForPerson()) != 0 {
		t.Fatal("a run about to decide for itself was shown")
	}
}

// A popup the watcher opened closes from its list once nothing waits; one the person opened, and
// one with an item, a note or a code open, stays.
func TestAutoGateClosesWhenNothingWaits(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := waitingRun(t, loopAwaiting)
	quits := func(m gateModel) bool {
		_, cmd := m.Update(gateTick{})
		if cmd == nil {
			return false
		}
		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()
		select {
		case msg := <-done:
			_, quit := msg.(tea.QuitMsg)
			return quit
		case <-time.After(200 * time.Millisecond):
			return false // the next refresh, two seconds away
		}
	}
	runs := []*loopRun{r}
	m := newGateModel(gateActions{list: func() []*loopRun { return runs }, allowed: func() error { return nil }, code: func() string { return "42" }, tab: func(*loopRun) string { return "" }})
	m.auto = true
	if quits(m) {
		t.Fatal("closed with an item waiting")
	}
	open, typing, manual := m, m, m
	open.list, typing.mode, manual.auto = false, gateConfirm, false
	_ = r.set(loopBaseline, "approved elsewhere", "test", nil)
	if !quits(m) {
		t.Error("stayed open with nothing waiting")
	}
	if quits(open) || quits(typing) || quits(manual) {
		t.Error("closed under the person")
	}
	runs = nil
	if !quits(m) {
		t.Error("stayed open on an empty list")
	}
	if quits(manual) {
		t.Error("closed a popup the person opened")
	}
}
