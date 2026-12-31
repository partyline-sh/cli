package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

// listenEnv is a repository with the automatic start on and a Claude session working in it, whose
// items the watcher starts through a stand-in that makes a real run and starts nothing.
func listenEnv(t *testing.T) (repo string, who loopSession) {
	t.Helper()
	repo, _ = backlogEnv(t)
	var fail error
	standInStarts(t, &fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	backlogStartLoop = func(dir string, s loopSession, f loopFlags) (*loopRun, string, error) {
		r := &loopRun{ID: newLoopID(), Repo: dir, Session: s.Keys, SessionEngine: s.Engine, Created: time.Now().UTC()}
		err := r.set(loopAwaiting, "brief 1 waiting for approval", "started", nil)
		return r, "loop " + r.ID + " started. " + loopAdvice(r), err
	}
	every := backlogListenEvery
	backlogListenEvery = 10 * time.Millisecond
	t.Cleanup(func() { backlogListenEvery = every })
	who = backlogSession(t, repo)
	engineAncestor = func() (int, string) { return os.Getpid(), "claude" } // a Claude session
	who = callingSession()
	if _, err := backlogRun("auto", "on"); err != nil {
		t.Fatal(err)
	}
	return repo, who
}

func listenItem(t *testing.T, title string) backlogItem {
	t.Helper()
	return backlogAddItem(t, "--title", title, "--brief", backlogFile(t, "b.md", batchBrief(title, "Do it.")), "--checks", "true")
}

func TestLoopBacklogListen(t *testing.T) {
	t.Run("exits when the watcher starts an item bound to the session", func(t *testing.T) {
		repo, who := listenEnv(t)
		item := listenItem(t, "CSV export")
		var out bytes.Buffer
		done := make(chan error, 1)
		go func() { done <- backlogListen(&out) }()
		for i := 0; !backlogListening(who.Keys); i++ {
			if i > 500 {
				t.Fatal("the listener never recorded itself")
			}
			time.Sleep(10 * time.Millisecond)
		}
		select {
		case err := <-done:
			t.Fatalf("the listener exited with nothing started: %v %q", err, out.String())
		case <-time.After(100 * time.Millisecond):
		}
		backlogAutoTick(time.Now()) // the watcher, which is no session
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the listener did not exit when its item was started")
		}
		runs := loopRuns()
		if len(runs) != 1 || backlogFind(t, item.ID) != nil {
			t.Fatalf("%d runs after the tick", len(runs))
		}
		run := runs[0]
		for _, want := range []string{"Backlog item " + item.ID, "CSV export", "loop " + run.ID, "run `ptln loop listen " + run.ID + "` in the background", "`ptln loop backlog listen` again"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("the listener's output lacks %q:\n%s", want, out.String())
			}
		}
		// The card and the note say the session has been told, because its listener was running.
		if want := "started from the backlog; the session in " + repo + " has been told"; !strings.Contains(run.Note, want) {
			t.Errorf("the run's note: %q, want %q", run.Note, want)
		}
		if backlogListening(who.Keys) || loopPending(run.ID) {
			t.Error("the listener left its record, or the notice unread")
		}
	})

	t.Run("an earlier start, unread, is told at once; a read one and another session's are not", func(t *testing.T) {
		repo, who := listenEnv(t)
		listenItem(t, "First")
		_, said, err := backlogStartLocked(withBacklog, backlogItems(t)[0].ID, nil, "")
		run := loopRuns()[0]
		pickup := "waiting for the session in " + repo + " to pick it up"
		if err != nil || !strings.Contains(said, pickup) || !strings.Contains(loopRuns()[0].Note, pickup) {
			t.Fatalf("started with no listener running: %q %v, note %q", said, err, run.Note)
		}
		if got := backlogStartedFor([]string{"session-two", "pane:%99"}); got != "" {
			t.Fatalf("another session's listener was told of it: %q", got)
		}
		var out bytes.Buffer
		done := make(chan error, 1)
		go func() { done <- backlogListen(&out) }()
		select {
		case err := <-done:
			if err != nil || !strings.Contains(out.String(), "ptln loop listen "+run.ID) {
				t.Fatalf("%v %q", err, out.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the listener did not exit for a start that had already happened")
		}
		// Read once: not told again. And a start the session's Stop hook delivered first is read.
		if got := backlogStartedFor(who.Keys); got != "" {
			t.Fatalf("told twice: %q", got)
		}
		_ = run.set(loopStopped, "test", "stopped", nil)
		listenItem(t, "Second")
		if _, _, err := backlogStart(backlogItems(t)[0].ID, nil, ""); err != nil {
			t.Fatal(err)
		}
		if got := loopStopReason(who.Keys); !strings.Contains(got, "Second") {
			t.Fatalf("the Stop hook did not deliver the start: %q", got)
		}
		if got := backlogStartedFor(who.Keys); got != "" {
			t.Fatalf("the listener would repeat what the hook delivered: %q", got)
		}
		// A loop the session started itself is not a backlog start.
		mine := &loopRun{ID: newLoopID(), Repo: repo, Session: who.Keys, Created: time.Now().UTC()}
		_ = mine.set(loopBuilding, "building", "test", nil)
		_ = loopPost(mine.ID, "round 1: findings")
		if got := backlogStartedFor(who.Keys); got != "" || !loopPending(mine.ID) {
			t.Fatalf("the backlog listener took a loop's own messages: %q", got)
		}
	})

	t.Run("refuses a caller that is no engine session", func(t *testing.T) {
		listenEnv(t)
		notASession(t)
		if _, err := backlogRun("listen"); err == nil || !strings.Contains(err.Error(), "this process is not one") {
			t.Fatalf("from a plain shell: %v", err)
		}
		t.Setenv("TMUX_PANE", "%9") // a shell pane has an identity and no engine
		if _, err := backlogRun("listen"); err == nil || !strings.Contains(err.Error(), "this process is not one") {
			t.Fatalf("from a shell pane: %v", err)
		}
		if _, err := backlogRun("listen", "extra"); err == nil {
			t.Fatal("listen took an argument")
		}
	})

	t.Run("add and edit --brief tell a Claude session to run it, and no other", func(t *testing.T) {
		repo, _ := listenEnv(t)
		brief := backlogFile(t, "b.md", goodBrief)
		said, err := backlogRun("add", "--title", "CSV export", "--brief", brief, "--checks", "true")
		if err != nil || !strings.HasSuffix(strings.TrimSpace(said), backlogListenAdvice) {
			t.Fatalf("add, bound to a Claude session, should end with the advice: %q %v", said, err)
		}
		idea := backlogAddItem(t, "--title", "Later", "--idea", "x")
		if said, _ := backlogRun("add", "--title", "Idea", "--idea", "y"); strings.Contains(said, "backlog listen") {
			t.Errorf("an idea cannot be started for anyone: %q", said)
		}
		if said, err := backlogRun("edit", idea.ID, "--brief", brief, "--checks", "true"); err != nil || !strings.HasSuffix(strings.TrimSpace(said), backlogListenAdvice) {
			t.Fatalf("edit --brief, bound to a Claude session: %q %v", said, err)
		}
		if said, _ := backlogRun("edit", idea.ID, "--title", "Renamed"); strings.Contains(said, "backlog listen") {
			t.Errorf("a title change binds nothing: %q", said)
		}
		// Bound to nobody (added for another checkout), and bound to codex: nothing to run.
		wt := worktreeOf(t, repo, "feat/other")
		if said, _ := backlogRun("add", "--title", "Elsewhere", "--brief", brief, "--checks", "true", "--repo", wt); strings.Contains(said, "backlog listen") {
			t.Errorf("an item bound to no session: %q", said)
		}
		engineAncestor = func() (int, string) { return os.Getpid(), "codex" }
		if said, _ := backlogRun("add", "--title", "Codex", "--brief", brief, "--checks", "true"); strings.Contains(said, "backlog listen") {
			t.Errorf("a codex session is woken when idle and needs no listener: %q", said)
		}
	})
}

// The Stop hook reminds a Claude session to keep a backlog listener running only when it has bound
// items waiting in a repository that starts them by itself, and no listener is running.
func TestLoopBacklogStopHookReminder(t *testing.T) {
	repo, who := listenEnv(t)
	now := time.Now()
	idle := chatStopInput{}
	listening := chatStopInput{}
	listening.BackgroundTasks = append(listening.BackgroundTasks, struct {
		Status  string `json:"status"`
		Command string `json:"command"`
	}{"running", "ptln loop backlog listen"})
	finished := listening
	finished.BackgroundTasks = append(finished.BackgroundTasks[:0:0], finished.BackgroundTasks...)
	finished.BackgroundTasks[0].Status = "completed"
	fresh := func() { _ = os.RemoveAll(strings.TrimSuffix(backlogListenerPath(who.Keys[0]), ".pid") + ".nudged") }

	if got := backlogStopReason(who.Keys, idle, now); got != "" {
		t.Fatalf("with nothing bound: %q", got)
	}
	idea := backlogAddItem(t, "--title", "Later", "--idea", "x")
	if got := backlogStopReason(who.Keys, idle, now); got != "" {
		t.Fatalf("an idea cannot be started for it: %q", got)
	}
	item := listenItem(t, "CSV export")
	got := backlogStopReason(who.Keys, idle, now)
	if !strings.Contains(got, "1 backlog item(s) bound to this session") || !strings.Contains(got, "Run `ptln loop backlog listen` with the Bash tool using run_in_background: true") {
		t.Fatalf("the reminder: %q", got)
	}
	if again := backlogStopReason(who.Keys, idle, now.Add(time.Minute)); again != "" {
		t.Fatalf("reminded again a minute later: %q", again)
	}
	if again := backlogStopReason(who.Keys, idle, now.Add(backlogNudgeEvery)); again == "" {
		t.Fatal("not reminded again after the interval")
	}
	for name, c := range map[string]struct {
		keys []string
		in   chatStopInput
	}{
		"a listener is running":          {who.Keys, listening},
		"the hook is already continuing": {who.Keys, chatStopInput{StopHookActive: true}},
		"another session":                {[]string{"session-two"}, idle},
	} {
		fresh()
		if got := backlogStopReason(c.keys, c.in, now); got != "" {
			t.Errorf("%s: reminded: %q", name, got)
		}
	}
	fresh()
	if got := backlogStopReason(who.Keys, finished, now); got == "" {
		t.Error("a listener that has exited counts as none: no reminder")
	}
	// Not a Claude session; a start that failed; the switch off: nothing to listen for.
	for name, change := range map[string]func(it *backlogItem){
		"a codex session":       func(it *backlogItem) { it.Session.Engine = "codex" },
		"a start that failed":   func(it *backlogItem) { it.Reason = "the reviewers could not be reached" },
		"bound to someone else": func(it *backlogItem) { it.Session.Keys = []string{"session-two"} },
	} {
		before := *backlogFind(t, item.ID)
		session := *before.Session
		_ = backlogEdit(item.ID, func(it *backlogItem) error { s := session; it.Session = &s; change(it); return nil })
		fresh()
		if got := backlogStopReason(who.Keys, idle, now); got != "" {
			t.Errorf("%s: reminded: %q", name, got)
		}
		_ = backlogEdit(item.ID, func(it *backlogItem) error { *it = before; return nil })
	}
	if _, err := backlogRun("auto", "off", "--repo", repo); err != nil {
		t.Fatal(err)
	}
	fresh()
	if got := backlogStopReason(who.Keys, idle, now); got != "" {
		t.Errorf("with the switch off: %q", got)
	}
	_ = idea
}
