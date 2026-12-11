package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ownOpened is an environment with one brief whose session is gone, own-session on, and the tick
// that opened its tab at `at`.
func ownOpened(t *testing.T, s *ownSeams) (*autoEnv, backlogItem, time.Time) {
	t.Helper()
	e := newAutoEnv(t)
	it := e.brief("A")
	sessionAlive = func(loopSession) bool { return false }
	if _, err := backlogRun("auto", "on", "--repo", e.repo, "--own-session"); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	backlogAutoTick(at)
	if s != nil && len(s.opens) != 1 {
		t.Fatalf("the tab was not opened: %v", s.opens)
	}
	return e, it, at
}

// The line is typed only into the session that was opened: a pane id that now carries another
// secret, or another process, is not it, and an opening past the limit is never typed into.
func TestBacklogHandoffIdentifiesItsPane(t *testing.T) {
	for what, change := range map[string]func(tm *ownTmux){
		"another session's secret": func(tm *ownTmux) { _ = os.WriteFile(filepath.Join(tm.dir, "key.%42"), []byte("someone-else"), 0o600) },
		"no secret on the pane":    func(tm *ownTmux) { _ = os.Remove(filepath.Join(tm.dir, "key.%42")) },
		"another process":          func(tm *ownTmux) { _ = os.WriteFile(filepath.Join(tm.dir, "pid.%42"), []byte("1"), 0o600) },
	} {
		t.Run("the pane id is reused with "+what, func(t *testing.T) {
			tm := newOwnTmux(t)
			tm.screen(ownScreens["codex"]["working"])
			_, it, at := ownOpened(t, nil)
			if len(tm.ran("new-window")) != 1 || len(tm.ran("set-option -p -t %42 "+backlogPaneOption)) != 1 {
				t.Fatalf("the tab was not opened and marked: %v", tm.ran("-t %42"))
			}
			// As after a tmux server restart: %42 exists, idle and empty, and is not that session.
			change(tm)
			tm.screen(ownScreens["codex"]["idle"])
			backlogAutoTick(at.Add(10 * time.Second))
			if typed := tm.ran("send-keys"); len(typed) != 0 {
				t.Fatalf("typed into a pane that is not the session opened: %v", typed)
			}
			if got := ownItem(t, it.ID); !strings.Contains(got.Reason, "could not hand the item to its session (the session exited)") {
				t.Errorf("the card says %q", got.Reason)
			}
		})
	}

	t.Run("an opening past the limit is failed before any attempt to type", func(t *testing.T) {
		s := standOwn(t)
		_, it, at := ownOpened(t, s)
		s.idle = true // its prompt is idle and empty, and it is the right pane: too late all the same
		backlogAutoTick(at.Add(backlogHandoffWait + time.Minute))
		if got := ownItem(t, it.ID); s.wakes != 0 || !strings.Contains(got.Reason, "could not hand the item to its session") {
			t.Errorf("typed %d times; the card says %q", s.wakes, got.Reason)
		}
	})

	t.Run("the typing is recorded before the line is typed, and taken back if it was not", func(t *testing.T) {
		s := standOwn(t)
		_, it, at := ownOpened(t, s)
		s.idle = true
		var during time.Time
		fails := true
		backlogWake = func(string, string) error {
			s.wakes++
			if b, err := loadBacklog(); err == nil && b.find(it.ID) != nil {
				during = b.find(it.ID).Opened.Typed
			}
			if fails {
				return os.ErrDeadlineExceeded
			}
			return nil
		}
		backlogAutoTick(at.Add(time.Second))
		if got := ownItem(t, it.ID); during.IsZero() || !got.Opened.Typed.IsZero() || s.wakes != 1 {
			t.Fatalf("a line that was not typed: on disk while typing %v, afterwards %v", during, got.Opened.Typed)
		}
		fails = false
		backlogAutoTick(at.Add(2 * time.Second))
		backlogAutoTick(at.Add(3 * time.Second))
		if got := ownItem(t, it.ID); got.Opened.Typed.IsZero() || s.wakes != 2 {
			t.Errorf("typed %d times, recorded %v", s.wakes, got.Opened.Typed)
		}
	})
}

// A tab is opened only when the backlog can record it: the mark is written first, and a tab that
// cannot be recorded once open is closed.
func TestBacklogOpensNoTabItCannotRecord(t *testing.T) {
	// A directory where the backlog's temporary file goes stops every write, whoever runs the test.
	block := func() { _ = os.Mkdir(backlogPath()+".tmp", 0o700) }
	t.Run("the backlog cannot be written", func(t *testing.T) {
		s := standOwn(t)
		e := newAutoEnv(t)
		e.brief("A")
		sessionAlive = func(loopSession) bool { return false }
		if _, err := backlogRun("auto", "on", "--repo", e.repo, "--own-session"); err != nil {
			t.Fatal(err)
		}
		block()
		for i := 0; i < 4; i++ {
			e.tick()
		}
		if len(s.opens) != 0 {
			t.Errorf("%d tabs were opened for an item that could not be marked", len(s.opens))
		}
	})
	t.Run("it cannot be written once the tab is open", func(t *testing.T) {
		s := standOwn(t)
		s.onOpen = block
		e, _, _ := ownOpened(t, s)
		for i := 0; i < 4; i++ {
			e.tick()
		}
		if len(s.opens) != 1 || len(s.closed) != 1 || s.closed[0] != "%42" {
			t.Errorf("opened %v, closed %v", s.opens, s.closed)
		}
	})
}

// An item whose session is open does not move and nothing moves ahead of it; and a session opened
// for an item that is no longer the head is still handed its item, or told why not.
func TestBacklogOpenedItemStaysInPlace(t *testing.T) {
	s := standOwn(t)
	e, it, at := ownOpened(t, s)
	time.Sleep(2 * time.Millisecond)
	other := e.brief("B")
	if err := backlogMove(it.ID, other.ID, "after"); err == nil || !strings.Contains(err.Error(), "has a session opened for it") {
		t.Errorf("the opened item moved: %v", err)
	}
	if err := backlogMove(other.ID, it.ID, "before"); err == nil || !strings.Contains(err.Error(), "nothing moves ahead of it") {
		t.Errorf("an item moved ahead of the opened one: %v", err)
	}
	for _, c := range boardColumns(at)[tabBacklog].Cards {
		if c.Backlog == it.ID && c.Movable {
			t.Error("the page offers to move the opened item")
		}
	}
	// As a backlog written before this rule could be: the opened item is second.
	if err := withBacklog(func(b *backlog) error { b.find(other.ID).Order = b.find(it.ID).Order - 1; return nil }); err != nil {
		t.Fatal(err)
	}
	backlogAutoTick(at.Add(time.Minute))
	if got := ownItem(t, other.ID); !strings.Contains(got.Held, "waiting for the session opened for "+it.ID) {
		t.Fatalf("the new head: %+v", got)
	}
	backlogAutoTick(at.Add(backlogHandoffWait + time.Second))
	backlogAutoTick(at.Add(backlogHandoffWait + 2*time.Second))
	if got := ownItem(t, it.ID); !strings.Contains(got.Reason, "could not hand the item to its session") {
		t.Errorf("the stranded item never resolved: %+v", got)
	}
	if got := ownItem(t, other.ID); strings.Contains(got.Held, "waiting for the session opened for") {
		t.Errorf("the head still waits for a session that failed: %q", got.Held)
	}
}

// Only an id partyline generated is an id: anything else in the file is an item that cannot
// start, so nothing else can reach the line typed into a session.
func TestBacklogRefusesAnIDItDidNotMake(t *testing.T) {
	s := standOwn(t)
	e := newAutoEnv(t)
	it := e.brief("A")
	sessionAlive = func(loopSession) bool { return false }
	data, err := os.ReadFile(backlogPath())
	if err != nil {
		t.Fatal(err)
	}
	const forged = "x`; touch /tmp/owned #"
	quoted := strings.ReplaceAll(forged, "`", "\\u0060")
	if err := os.WriteFile(backlogPath(), []byte(strings.Replace(string(data), `"id": "`+it.ID+`"`, `"id": "`+quoted+`"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backlogRun("auto", "on", "--repo", e.repo, "--own-session"); err != nil {
		t.Fatal(err)
	}
	e.tick()
	b, err := loadBacklog()
	if err != nil || len(b.Items) != 1 || b.Items[0].ID != forged || !strings.Contains(b.Items[0].Reason, "its id is not one partyline made") {
		t.Fatalf("the forged item: %+v %v", b.Items, err)
	}
	if len(s.opens) != 0 || s.wakes != 0 {
		t.Errorf("a session was opened or typed into for it: %v", s.opens)
	}
}
