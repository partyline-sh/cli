package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ownTmux puts a stand-in for tmux, and stand-in engine binaries that are never run, first on the
// path. The stand-in logs every command, answers new-window with pane %42, shows whatever screen
// the test last set, and says the person is looking at pane %1. Each pane has its own identity:
// the secret set on it with set-option is kept per pane and read back per pane, and its process
// is the pid in pid.<pane>, so a pane id that now belongs to another session answers differently.
type ownTmux struct {
	t   *testing.T
	dir string
}

func newOwnTmux(t *testing.T) *ownTmux {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-test-own")
	t.Setenv("OWN_TMUX_DIR", dir)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$OWN_TMUX_DIR/log"
if [ "$1" = -V ]; then echo "tmux 3.7c"; exit; fi
shift 2
if [ "$1" = -f ]; then shift 2; fi
case "$1" in
new-window) echo "%42";;
capture-pane) cat "$OWN_TMUX_DIR/screen";;
list-clients) echo "%1";;
set-option) if [ "$5" = "@ptln_backlog" ]; then printf '%s' "$6" > "$OWN_TMUX_DIR/key.$4"; fi;;
show-options) if [ "$6" = "@ptln_backlog" ]; then cat "$OWN_TMUX_DIR/key.$5" 2>/dev/null || exit 1; fi;;
display-message) case "$*" in *"#{pane_pid}"*) cat "$OWN_TMUX_DIR/pid.$4" 2>/dev/null || exit 1;; esac;;
esac
`
	// The pane the stand-in opens runs this test's own process, which is alive and has a start time.
	if err := os.WriteFile(filepath.Join(dir, "pid.%42"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"tmux": script, "claude": "#!/bin/sh\nexit 1\n", "codex": "#!/bin/sh\nexit 1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return &ownTmux{t, dir}
}

func (o *ownTmux) screen(s string) {
	o.t.Helper()
	if err := os.WriteFile(filepath.Join(o.dir, "screen"), []byte(s), 0o600); err != nil {
		o.t.Fatal(err)
	}
}

// ran is the logged tmux commands that contain what.
func (o *ownTmux) ran(what string) []string {
	b, _ := os.ReadFile(filepath.Join(o.dir, "log"))
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, what) {
			out = append(out, line)
		}
	}
	return out
}

// Each engine's screens, with their colours: an idle, empty prompt, and the three in which
// nothing may be typed.
var ownScreens = map[string]map[string]string{
	"claude": {
		"idle":     "──────────\n\x1b[39m❯ \n──────────\n  work (backlog-work)\n  ⏵⏵ accept edits on",
		"working":  "⏺ Bash(go test ./...)\n  ⎿  Running…\n✽ Ebbing… (39s · ↓ 2.3k tokens)\n──────\n❯ \n──────\n  work (backlog-work)",
		"approval": "Bash command\n  rm -rf build\nDo you want to proceed?\n❯ 1. Yes\n  2. Yes, and don't ask again for rm commands\n  3. No, and tell the agent what to do differently (esc)",
		"typed":    "──────────\n\x1b[39m❯ half a thought\n──────────\n  work (backlog-work)",
	},
	"codex": {
		"idle":     "  1 background terminal running\n\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n  acme/coder low · ~/work",
		"working":  "• Working (1m 12s • esc to interrupt)\n› Ask Codex to do anything",
		"approval": "Would you like to run the following command?\n  $ go test ./...\n› 1. Yes, proceed (y)\n  2. Yes, and don't ask again (a)\n  3. No, and tell Codex what to do differently (esc)",
		"typed":    "  1 background terminal running\n\x1b[1m›\x1b[0m fix the build\n  acme/coder low",
	},
}

func ownItem(t *testing.T, id string) backlogItem {
	t.Helper()
	for _, it := range backlogItems(t) {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("item %s is no longer in the backlog", id)
	return backlogItem{}
}

func TestBacklogOpensItsOwnSession(t *testing.T) {
	const secret = "Rotate widget cache"
	gone := func(*autoEnv) { sessionAlive = func(loopSession) bool { return false } }
	own := func(e *autoEnv, engine ...string) {
		e.t.Helper()
		if out, err := backlogRun(append([]string{"auto", "on", "--repo", e.repo, "--own-session"}, engine...)...); err != nil || !strings.Contains(out, "opens a session") {
			e.t.Fatalf("auto on --own-session: %q %v", out, err)
		}
	}

	// Against a tmux stand-in, for each engine: one tab, opened detached; the line typed only once
	// the pane shows an idle, empty prompt; and nothing of the item in it but its id.
	for _, engine := range backlogOwnEngines {
		t.Run("a tab and one line, on "+engine, func(t *testing.T) {
			e := newAutoEnv(t)
			tm := newOwnTmux(t)
			it := e.brief(secret)
			gone(e)
			// With the setting off this is today's stop, now with its cause stored beside it.
			e.tick()
			if held := ownItem(t, it.ID); !strings.Contains(held.Reason, "the session that added it is gone") || held.Cause != backlogCauseNoSession || len(tm.ran("new-window")) != 0 {
				t.Fatalf("with the setting off: %+v, tabs %v", held, tm.ran("new-window"))
			}
			// Turned on: the item held for want of a session is picked up, and a tab is opened.
			own(e, engine)
			tm.screen(ownScreens[engine]["working"])
			e.tick()
			opened := ownItem(t, it.ID)
			tabs := tm.ran("new-window")
			if len(tabs) != 1 || !strings.Contains(tabs[0], "new-window -d ") || !strings.Contains(tabs[0], "-c "+e.repo) || !strings.Contains(tabs[0], " "+engine) {
				t.Fatalf("tabs opened: %v", tabs)
			}
			if opened.Opened == nil || opened.Opened.Pane != "%42" || opened.Opened.Engine != engine || opened.Opened.Opening || opened.Opened.PID != os.Getpid() || len(opened.Opened.Key) != 64 || opened.Reason != "" || opened.Cause != "" ||
				!strings.Contains(opened.Held, "opened a session for this item (tab "+opened.Opened.Tab+")") {
				t.Fatalf("the item after its tab opened: %+v", opened)
			}
			// Nothing is typed while it works, asks for approval, or has something in its prompt.
			for _, state := range []string{"working", "approval", "typed"} {
				tm.screen(ownScreens[engine][state])
				e.tick()
				if typed := tm.ran("send-keys"); len(typed) != 0 {
					t.Fatalf("typed into a pane that is %s: %v", state, typed)
				}
			}
			tm.screen(ownScreens[engine]["idle"])
			e.tick()
			typed := tm.ran("send-keys")
			if len(typed) != 2 || !strings.Contains(typed[0], "-t %42 -l -- Run `ptln loop backlog start "+it.ID+"`") || !strings.HasSuffix(typed[1], "-t %42 Enter") {
				t.Fatalf("typed: %v", typed)
			}
			for _, word := range append(strings.Fields(secret), "Goal", "Checks") {
				if strings.Contains(typed[0], word) {
					t.Errorf("the typed line carries %q of the item: %s", word, typed[0])
				}
			}
			// The tab that had focus keeps it: nothing selects, switches or attaches.
			for _, focus := range []string{"select-window", "select-pane", "switch-client", "attach"} {
				if got := tm.ran(focus); len(got) != 0 {
					t.Errorf("focus was taken: %v", got)
				}
			}
			// Later ticks open no second tab and type nothing more; nothing was started by the queue.
			e.tick()
			e.tick()
			if len(tm.ran("new-window")) != 1 || len(tm.ran("send-keys")) != 2 || e.starts() != 0 || ownItem(t, it.ID).Opened.Typed.IsZero() {
				t.Errorf("after the handoff: tabs %v, typed %v, starts %d", tm.ran("new-window"), tm.ran("send-keys"), e.starts())
			}
		})
	}

	stand := standOwn // the rest stand in for the tab and the typing, and count them

	t.Run("no bound session and no engine named: held, nothing launched", func(t *testing.T) {
		e, s := newAutoEnv(t), stand(t)
		it := e.brief("A")
		if err := backlogEdit(it.ID, func(it *backlogItem) error { it.Session = nil; return nil }); err != nil {
			t.Fatal(err)
		}
		own(e)
		e.tick()
		if got := ownItem(t, it.ID); !strings.Contains(got.Held, "name an engine with `ptln loop backlog auto on --own-session <engine>`") || len(s.opens) != 0 {
			t.Errorf("held %q, opened %v", got.Held, s.opens)
		}
		own(e, "claude") // named: now it has one
		e.tick()
		if len(s.opens) != 1 || !strings.HasPrefix(s.opens[0], "claude in ") {
			t.Errorf("with an engine named: %v", s.opens)
		}
	})

	t.Run("an idea at the top: nothing launched", func(t *testing.T) {
		e, s := newAutoEnv(t), stand(t)
		idea := backlogAddItem(t, "--title", "Think", "--idea", "about it", "--repo", e.repo)
		e.brief("A")
		gone(e)
		own(e, "codex")
		e.tick()
		if got := ownItem(t, idea.ID); got.Held != "needs a brief" || len(s.opens) != 0 || got.Opened != nil {
			t.Errorf("held %q, opened %v", got.Held, s.opens)
		}
	})

	t.Run("the pane never becomes idle, or the session exits", func(t *testing.T) {
		for _, exits := range []bool{false, true} {
			e, s := newAutoEnv(t), stand(t)
			it := e.brief("A")
			gone(e)
			own(e)
			now := time.Now()
			backlogAutoTick(now)
			backlogAutoTick(now.Add(time.Minute))
			if got := ownItem(t, it.ID); len(s.opens) != 1 || got.Reason != "" || s.asked == 0 || s.wakes != 0 {
				t.Fatalf("a minute in: %+v, opens %v", got, s.opens)
			}
			s.alive = !exits
			backlogAutoTick(now.Add(backlogHandoffWait + time.Second))
			got := ownItem(t, it.ID)
			if !strings.Contains(got.Reason, "could not hand the item to its session") || !strings.Contains(got.Reason, "ptln loop backlog start "+it.ID) {
				t.Fatalf("exits=%v: the card says %q", exits, got.Reason)
			}
			for i := 0; i < 3; i++ {
				backlogAutoTick(now.Add(backlogHandoffWait + time.Duration(i+2)*time.Minute))
			}
			if len(s.opens) != 1 || e.starts() != 0 {
				t.Errorf("exits=%v: a second session was opened, or something started: %v", exits, s.opens)
			}
		}
	})

	t.Run("every stop condition still holds, and nothing opens while a loop runs", func(t *testing.T) {
		for name, arrange := range map[string]func(e *autoEnv) string{
			"the last loop failed": func(e *autoEnv) string { e.lastLoop(loopFailed, ""); return "failed" },
			"uncommitted changes": func(e *autoEnv) string {
				_ = os.WriteFile(filepath.Join(e.repo, "half-done.txt"), []byte("x\n"), 0o644)
				return "uncommitted changes"
			},
			"another branch":  func(e *autoEnv) string { onBranch(e.t, e.repo, "something-else"); return "something-else" },
			"a loop running":  func(e *autoEnv) string { e.lastLoop(loopBuilding, ""); return "" },
			"a low allowance": func(e *autoEnv) string { e.quota = readings(80, 80, 10, 80); return "Codex has 10%" },
		} {
			e, s := newAutoEnv(t), stand(t)
			it := e.brief("A")
			gone(e)
			own(e)
			says := arrange(e)
			e.tick()
			if got := ownItem(t, it.ID); len(s.opens) != 0 || got.Opened != nil || !strings.Contains(got.Held, says) {
				t.Errorf("%s: held %q, opened %v", name, got.Held, s.opens)
			}
		}
	})

	t.Run("only the account about to be launched is low", func(t *testing.T) {
		e, s := newAutoEnv(t), stand(t)
		// The loop's own models are all on Codex; the session to open is on Claude.
		if err := saveSettings(loopSettings{Builder: []string{"codex:acme/coder:low"}, Reviewers: [][]string{{"codex:acme/coder:low"}}}); err != nil {
			t.Fatal(err)
		}
		it := e.batch("A")
		gone(e)
		own(e, "claude")
		e.quota = readings(10, 80, 80, 80)
		e.tick()
		if got := ownItem(t, it.ID); len(s.opens) != 0 || !strings.Contains(got.Held, "Claude has 10% of its weekly allowance left") {
			t.Errorf("held %q, opened %v", got.Held, s.opens)
		}
		e.quota = readings(80, 80, 80, 80)
		e.tick()
		if len(s.opens) != 1 {
			t.Errorf("with the allowance back: %v", s.opens)
		}
	})

	t.Run("off to on recovers only the missing-session cause", func(t *testing.T) {
		e, s := newAutoEnv(t), stand(t)
		failed := e.brief("A")
		if err := backlogEdit(failed.ID, func(it *backlogItem) error { it.Reason = "the checks could not be run"; return nil }); err != nil {
			t.Fatal(err)
		}
		gone(e)
		own(e)
		e.tick()
		if got := ownItem(t, failed.ID); len(s.opens) != 0 || got.Reason != "the checks could not be run" {
			t.Errorf("an item held for a failed start was picked up: %+v %v", got, s.opens)
		}
	})

	t.Run("the setting takes claude or codex, and auto on alone turns it off", func(t *testing.T) {
		e := newAutoEnv(t)
		if _, err := backlogRun("auto", "on", "--repo", e.repo, "--own-session", "gemini"); err == nil || !strings.Contains(err.Error(), "only claude and codex") {
			t.Errorf("another engine: %v", err)
		}
		own(e, "codex")
		if out, _ := backlogRun("ls"); !strings.Contains(out, "opens a session of its own") {
			t.Errorf("ls does not say so:\n%s", out)
		}
		if _, err := backlogRun("auto", "on", "--repo", e.repo); err != nil {
			t.Fatal(err)
		}
		if b, _ := loadBacklog(); len(b.Own) != 0 || len(b.Auto) != 1 {
			t.Errorf("auto on alone: own %v auto %v", b.Own, b.Auto)
		}
	})
}

// ownSeams stand in for the tab, its identity, its prompt and the typing, and count them.
type ownSeams struct {
	opens  []string
	closed []string
	asked  int // how often the prompt was looked at
	wakes  int
	idle   bool
	alive  bool
	openTo error
	onOpen func()
}

func standOwn(t *testing.T) *ownSeams {
	s := &ownSeams{alive: true}
	open, shut, wake, ours, ready := backlogOpenSession, backlogCloseTab, backlogWake, backlogPaneOurs, backlogPaneReady
	t.Cleanup(func() {
		backlogOpenSession, backlogCloseTab, backlogWake, backlogPaneOurs, backlogPaneReady = open, shut, wake, ours, ready
	})
	backlogOpenSession = func(engine, dir, title, key string) (backlogOpened, error) {
		s.opens = append(s.opens, engine+" in "+dir)
		if s.onOpen != nil {
			s.onOpen()
		}
		return backlogOpened{Pane: "%42", PID: os.Getpid(), Started: "then"}, s.openTo
	}
	backlogCloseTab = func(pane string) { s.closed = append(s.closed, pane) }
	backlogWake = func(string, string) error { s.wakes++; return nil }
	backlogPaneReady = func(string) bool { s.asked++; return s.idle }
	backlogPaneOurs = func(backlogOpened) bool { return s.alive }
	return s
}
