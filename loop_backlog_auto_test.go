package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// autoEnv is a repository with the switch on, a session that owns what it adds, both start paths
// stood in for, and allowance readings the test sets. The tick then runs as the watcher does: with
// no session of its own.
type autoEnv struct {
	t       *testing.T
	repo    string // the main checkout
	who     loopSession
	fail    error
	loops   *[]startCall
	batches *[]startCall
	quota   menuQuota
	prs     map[string]string // what gh would say of a pull request, by the PR as recorded
	asked   []string
}

func newAutoEnv(t *testing.T) *autoEnv {
	t.Helper()
	alpha, _ := backlogEnv(t)
	e := &autoEnv{t: t, prs: map[string]string{}}
	e.repo = alpha
	e.loops, e.batches = standInStarts(t, &e.fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	oldQuota := backlogQuota
	e.quota = readings(80, 80, 80, 80)
	backlogQuota = func([]limitAccount, time.Time) menuQuota { return e.quota }
	// Nothing here asks gh: what it would say about a pull request is e.prs, answered at once.
	oldAsk, oldBackground := backlogAskPR, backlogInBackground
	backlogAskPR = func(_, pr string) prCheck { e.asked = append(e.asked, pr); return prCheck{PRState: e.prs[pr]} }
	backlogInBackground = func(ask func()) { ask() }
	backlogPRAsked.Clear()
	t.Cleanup(func() { backlogQuota, backlogAskPR, backlogInBackground = oldQuota, oldAsk, oldBackground })
	if err := saveSettings(loopSettings{Builder: []string{"claude:sonnet:medium"}, Reviewers: [][]string{{"codex:gpt-5:low"}}}); err != nil {
		t.Fatal(err)
	}
	e.who = backlogSession(t, alpha)
	if _, err := backlogRun("auto", "on", "--repo", e.repo); err != nil {
		t.Fatal(err)
	}
	return e
}

// readings is a Claude and a Codex account with these percentages left: weekly, then 5-hour. A
// negative figure is a window with no reading.
func readings(claudeWeek, claudeFive, codexWeek, codexFive float64) menuQuota {
	window := func(left float64) *quotaWindow {
		if left < 0 {
			return nil
		}
		used := 100 - left
		return &quotaWindow{Used: &used}
	}
	return menuQuota{{"Claude", quotaSnapshot{Week: window(claudeWeek), Five: window(claudeFive)}}, {"Codex", quotaSnapshot{Week: window(codexWeek), Five: window(codexFive)}}}
}

func (e *autoEnv) brief(title string) backlogItem {
	e.t.Helper()
	return backlogAddItem(e.t, "--title", title, "--brief", backlogFile(e.t, "b.md", goodBrief), "--checks", "true", "--repo", e.repo)
}

func (e *autoEnv) batch(title string) backlogItem {
	e.t.Helper()
	return backlogAddItem(e.t, "--title", title, "--brief", backlogFile(e.t, "1.md", batchBrief(title+" one", "Do one.")), "--brief", backlogFile(e.t, "2.md", batchBrief(title+" two", "Do two.")), "--checks", "true", "--repo", e.repo)
}

// lastLoop records a loop in the repository in this state, as the newest one there.
func (e *autoEnv) lastLoop(state, pr string) *loopRun {
	e.t.Helper()
	r := &loopRun{ID: newLoopID(), Repo: e.repo, State: state, PR: pr, Created: time.Now().UTC()}
	if err := r.save(loopEvent{Type: "test"}); err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *autoEnv) starts() int { return len(*e.loops) + len(*e.batches) }

func (e *autoEnv) tick() { backlogAutoTick(time.Now()) }

func TestLoopBacklogAutoStartAndItsStops(t *testing.T) {
	// Each stop condition holds the top item, says why on its card, and starts nothing; with it
	// gone the same tick starts the item.
	stops := []struct {
		name    string
		arrange func(e *autoEnv) (undo func())
		says    string
	}{
		{"the last loop failed", func(e *autoEnv) func() {
			r := e.lastLoop(loopFailed, "")
			return func() { _ = os.RemoveAll(loopDir(r.ID)) }
		}, "failed"},
		{"the last loop was stopped", func(e *autoEnv) func() {
			r := e.lastLoop(loopStopped, "")
			return func() { _ = os.RemoveAll(loopDir(r.ID)) }
		}, "was stopped"},
		{"its pull request is still open", func(e *autoEnv) func() {
			r := e.lastLoop(loopPRReady, "12")
			savePRChecks(map[string]prCheck{prChecksKey(r): {PRState: "open"}})
			return func() { savePRChecks(map[string]prCheck{prChecksKey(r): {PRState: "merged"}}) }
		}, "PR #12"},
		{"its pull request's state is not known", func(e *autoEnv) func() {
			r := e.lastLoop(loopPRReady, "https://example.com/acme/tools/pull/7")
			return func() { savePRChecks(map[string]prCheck{prChecksKey(r): {PRState: "closed"}}) }
		}, "PR #7"},
		{"its checkout is on another branch", func(e *autoEnv) func() {
			onBranch(e.t, e.repo, "something-else")
			return func() { onBranch(e.t, e.repo, "backlog-work") }
		}, "is on something-else, not on backlog-work as when it was added"},
		{"its checkout is on the default branch", func(e *autoEnv) func() {
			// As if the items had been added from a checkout of main.
			recorded := func(branch string) {
				onBranch(e.t, e.repo, branch)
				_ = withBacklog(func(b *backlog) error {
					for i := range b.Items {
						b.Items[i].Branch = branch
					}
					return nil
				})
			}
			recorded("main")
			return func() { recorded("backlog-work") }
		}, "is on main, the repository's default branch"},
		{"its checkout has uncommitted changes", func(e *autoEnv) func() {
			path := filepath.Join(e.repo, "half-done.txt")
			_ = os.WriteFile(path, []byte("work in progress\n"), 0o644)
			return func() { _ = os.Remove(path) }
		}, "uncommitted changes"},
		{"an account is under 15% of its weekly allowance", func(e *autoEnv) func() {
			e.quota = readings(80, 80, 14, 80)
			return func() { e.quota = readings(80, 80, 15, 80) }
		}, "Codex has 14% of its weekly allowance left, under 15%"},
		{"an account is under 15% of its 5-hour allowance", func(e *autoEnv) func() {
			e.quota = readings(80, 9, 80, 80)
			return func() { e.quota = readings(80, 15, 80, 80) }
		}, "Claude has 9% of its 5-hour allowance left, under 15%"},
		{"the settings raise the figure", func(e *autoEnv) func() {
			s, _ := loadSettings()
			forty := 40
			s.UsageAutoMinLeft = &forty
			_ = saveSettings(s)
			e.quota = readings(80, 80, 30, 80)
			return func() { e.quota = readings(80, 80, 40, 80) }
		}, "Codex has 30% of its weekly allowance left, under 40%"},
	}
	for _, c := range stops {
		t.Run(c.name, func(t *testing.T) {
			e := newAutoEnv(t)
			top, below := e.brief("Top"), e.brief("Below")
			undo := c.arrange(e)
			e.tick()
			e.tick()
			held := backlogFind(t, top.ID)
			if e.starts() != 0 || held == nil || !strings.Contains(held.Held, c.says) || held.state() != "held" {
				t.Fatalf("%d starts; the top card says %+v, want it held with %q", e.starts(), held, c.says)
			}
			if b := backlogFind(t, below.ID); b.Held != "" || b.Order != below.Order {
				t.Errorf("the card below was touched: %+v", b)
			}
			if out, _ := backlogRun("ls"); !strings.Contains(out, "held: ") || !strings.Contains(out, c.says) {
				t.Errorf("ls does not say why:\n%s", out)
			}
			undo()
			e.tick()
			if e.starts() != 1 || backlogFind(t, top.ID) != nil || backlogFind(t, below.ID) == nil {
				t.Fatalf("with the stop gone: %d starts", e.starts())
			}
		})
	}

	t.Run("all clear starts exactly one item", func(t *testing.T) {
		e := newAutoEnv(t)
		e.lastLoop(loopPRReady, "") // done on the board, no pull request recorded: finished
		top, below := e.brief("Top"), e.brief("Below")
		e.tick()
		if e.starts() != 1 || len(*e.loops) != 1 || backlogFind(t, top.ID) != nil || backlogFind(t, below.ID) == nil {
			t.Fatalf("one tick: %d starts", e.starts())
		}
		call := (*e.loops)[0]
		if call.f.brief != goodBrief || call.dir != e.repo || call.who.Keys[0] != e.who.Keys[0] {
			t.Fatalf("the automatic start went through the loop start path with: %+v", call)
		}
	})

	t.Run("three batches in a row", func(t *testing.T) {
		e := newAutoEnv(t)
		// The batch start path, stood in for by one that records a real two-step batch and starts
		// nothing: the reviewers, the builders and the approval are not this test's.
		var runs []*loopRun
		backlogStartBatch = func(dir string, who loopSession, f loopFlags) (*loopRun, string, error) {
			_, r, err := recordBatch(dir, who, f.checks, f.review, f.briefs, nil)
			if err == nil {
				err = r.set(loopBuilding, "step 1", "test", nil)
				runs = append(runs, r)
			}
			return r, "", err
		}
		one, two, three := e.batch("First"), e.batch("Second"), e.batch("Third")
		// finish ends the batch's current step; last says it was the batch's last step.
		finish := func(r *loopRun, last bool) *loopRun {
			_ = r.set(loopPRReady, "passed", "pr_ready", nil)
			if !last {
				next := &loopRun{ID: newLoopID(), Repo: r.Repo, Batch: r.Batch, Step: 2, Created: time.Now().UTC().Add(time.Second)}
				_ = next.set(loopBuilding, "step 2", "test", nil)
				_ = withBatch(r.Batch, func(b *loopBatch) error { b.Runs = append(b.Runs, next.ID); b.Ends = []string{"c1"}; return nil })
				return next
			}
			_ = withBatch(r.Batch, func(b *loopBatch) error { b.Ends = []string{"c1", "c2"}; return nil })
			return r
		}
		waiting := func() []string {
			var ids []string
			for _, it := range backlogItems(t) {
				ids = append(ids, it.ID)
			}
			return ids
		}
		e.tick()
		if len(runs) != 1 || strings.Join(waiting(), ",") != two.ID+","+three.ID {
			t.Fatalf("the first batch: %d started, waiting %v", len(runs), waiting())
		}
		made, _ := loadBatch(runs[0].Batch)
		if len(made.Briefs) != 2 || !strings.Contains(made.Briefs[0], "First one") || !strings.Contains(made.Briefs[1], "First two") {
			t.Fatalf("the batch that started is not %s's: %+v", one.ID, made.Briefs)
		}
		e.tick() // step 1 is building
		step := finish(runs[0], false)
		e.tick() // step 1 passed, step 2 is building: the batch is not finished
		_ = step.set(loopPRReady, "passed", "pr_ready", nil)
		e.tick() // step 2 passed, but the batch has not recorded where it ended
		if len(runs) != 1 {
			t.Fatalf("the second batch started before the first's last step was finished (%d started)", len(runs))
		}
		finish(step, true)
		e.tick()
		if len(runs) != 2 || strings.Join(waiting(), ",") != three.ID {
			t.Fatalf("the second batch: %d started, waiting %v", len(runs), waiting())
		}
		e.tick()
		if len(runs) != 2 {
			t.Fatal("the third batch started while the second runs")
		}
		finish(finish(runs[1], false), true)
		e.tick()
		if len(runs) != 3 || len(waiting()) != 0 {
			t.Fatalf("the third batch: %d started, waiting %v", len(runs), waiting())
		}
	})

	t.Run("an idea at the top stops the queue", func(t *testing.T) {
		e := newAutoEnv(t)
		idea := backlogAddItem(t, "--title", "Some day", "--idea", "a thought", "--repo", e.repo)
		below := e.brief("Ready to go")
		e.tick()
		e.tick()
		if it := backlogFind(t, idea.ID); e.starts() != 0 || it.Held != "needs a brief" || it.Status != "" {
			t.Fatalf("%d starts; the idea's card: %+v", e.starts(), it)
		}
		if backlogFind(t, below.ID) == nil {
			t.Fatal("a brief jumped ahead of the idea")
		}
		// Given its brief, it is the one that starts; the brief below still waits its turn.
		if _, err := backlogRun("edit", idea.ID, "--brief", backlogFile(t, "b.md", batchBrief("Some day", "Do it.")), "--checks", "true"); err != nil {
			t.Fatal(err)
		}
		e.tick()
		if e.starts() != 1 || !strings.Contains((*e.loops)[0].f.brief, "# Some day") || backlogFind(t, below.ID) == nil {
			t.Fatalf("after the idea got its brief: %d starts", e.starts())
		}
	})

	t.Run("a failed start is not retried", func(t *testing.T) {
		e := newAutoEnv(t)
		top, below := e.brief("Top"), e.brief("Below")
		e.fail = errors.New("the reviewers could not be reached")
		e.tick()
		e.fail = nil
		e.tick()
		e.tick()
		if it := backlogFind(t, top.ID); e.starts() != 1 || it == nil || it.Reason != "the reviewers could not be reached" || it.state() != "not started" || backlogFind(t, below.ID) == nil {
			t.Fatalf("%d start attempts; the card: %+v", e.starts(), it)
		}
		// The person acts: s on the card (or `backlog start`), and the queue moves again.
		if _, _, err := backlogStart(top.ID, nil, ""); err != nil {
			t.Fatal(err)
		}
		e.tick()
		if e.starts() != 3 || len(backlogItems(t)) != 0 {
			t.Fatalf("after the person started it: %d starts, %d waiting", e.starts(), len(backlogItems(t)))
		}
	})

	t.Run("with the switch off nothing starts", func(t *testing.T) {
		e := newAutoEnv(t)
		if out, err := backlogRun("auto", "off", "--repo", e.repo); err != nil || !strings.Contains(out, "only when you start them") {
			t.Fatalf("auto off: %q %v", out, err)
		}
		e.brief("Top")
		e.batch("Below")
		for _, arrange := range []func(){func() {}, func() { e.lastLoop(loopPRReady, "") }, func() { e.lastLoop(loopFailed, "") }, func() { e.quota = readings(1, 1, 1, 1) }} {
			arrange()
			e.tick()
		}
		if e.starts() != 0 || len(backlogItems(t)) != 2 || backlogItems(t)[0].Held != "" {
			t.Fatalf("with the switch off: %d starts, %+v", e.starts(), backlogItems(t))
		}
		// Off is the default: a repository nobody switched on.
		b, _ := loadBacklog()
		if len(b.Auto) != 0 {
			t.Fatalf("auto: %+v", b.Auto)
		}
	})

	t.Run("an account with no reading does not block", func(t *testing.T) {
		e := newAutoEnv(t)
		e.quota = readings(80, 80, -1, -1)
		running := e.lastLoop(loopBuilding, "")
		top := e.brief("Top")
		e.tick()
		if it := backlogFind(t, top.ID); e.starts() != 0 || it.Held != "" || it.Note != "allowance not known for Codex" || !strings.Contains(it.where(), "waiting · allowance not known for Codex") {
			t.Fatalf("while a loop runs the card should wait and say the allowance is not known: %+v", it)
		}
		_ = running.set(loopPRReady, "passed", "pr_ready", nil)
		e.tick()
		if e.starts() != 1 || backlogFind(t, top.ID) != nil {
			t.Fatalf("an account with no reading blocked the start: %d starts", e.starts())
		}
	})

	t.Run("the switch is shown", func(t *testing.T) {
		e := newAutoEnv(t)
		name := filepath.Base(e.repo)
		idea := backlogAddItem(t, "--title", "Some day", "--idea", "a thought", "--repo", e.repo)
		e.tick()
		out, _ := backlogRun("ls")
		if !strings.Contains(out, "starts the next item by itself when a loop finishes: "+name) || !strings.Contains(out, "held: needs a brief") {
			t.Errorf("ls:\n%s", out)
		}
		m := newTabModel(tabActions{rows: tabBoardRows, detail: tabDetailText, now: time.Now, backlog: tabBacklogStore()})
		m.col = tabBacklog
		m.selectCard()
		plain := gateANSI.ReplaceAllString(m.View().Content, "")
		if !strings.Contains(plain, "auto: "+name) || !strings.Contains(plain, "held · needs a brief") {
			t.Errorf("the board does not show the switch and the hold:\n%s", plain)
		}
		if text := tabDetailText(tabRow{Backlog: idea.ID}); !strings.Contains(text, "held: needs a brief") {
			t.Errorf("the open card:\n%s", text)
		}
		for _, bad := range [][]string{{"auto"}, {"auto", "maybe"}, {"auto", "on", "--repo", t.TempDir()}} {
			if _, err := backlogRun(bad...); err == nil {
				t.Errorf("%v was accepted", bad)
			}
		}
		if _, err := backlogRun("auto", "off", "--repo", e.repo); err != nil {
			t.Fatal(err)
		}
		if out, _ := backlogRun("ls"); strings.Contains(out, "by itself") || strings.Contains(out, "held") {
			t.Errorf("after auto off, ls:\n%s", out)
		}
		forty := 140
		if err := (loopSettings{UsageAutoMinLeft: &forty}).validate(); err == nil {
			t.Error("usage_auto_min_left of 140 was accepted")
		}
	})
}
