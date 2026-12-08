package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Fixes from the review of the unattended start. Each test here fails on the code as reviewed.

func commitIn(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", name}, {"commit", "-q", "-m", "add " + name}} {
		if out, err := gitMem(dir, args...); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// realStarts puts the real loop start and batch start paths and the real liveness check in place,
// with the settings chosen, so a start goes all the way to a run. No engine runs: reviewers and
// rounds are the test binary's stand-ins.
func realStarts(t *testing.T) {
	t.Helper()
	t.Setenv("TMUX", "")
	if err := saveSettings(loopSettings{Builder: []string{"claude:sonnet:medium"}, Reviewers: [][]string{{"codex:gpt-5:low"}}}); err != nil {
		t.Fatal(err)
	}
}

// notASession makes this process what the board and the watcher are: no session at all.
func notASession(t *testing.T) {
	t.Helper()
	t.Setenv("PARTYLINE_SESSION_KEY", "")
	chatAncestorPane = func() string { return "" }
	engineAncestor = func() (int, string) { return 0, "" }
}

// 1. A failed last loop still holds the queue after its worktree is removed.
func TestLoopBacklogSeesAFailedLoopWhoseWorktreeIsGone(t *testing.T) {
	e := newAutoEnv(t)
	wt := worktreeOf(t, e.repo, "feat/gone")
	failed := &loopRun{ID: newLoopID(), Repo: wt, State: loopBuilding, Created: time.Now().UTC()}
	if err := failed.save(loopEvent{Type: "test"}); err != nil {
		t.Fatal(err)
	}
	common, _ := backlogRepo(e.repo)
	if failed.Common != common {
		t.Fatalf("a run records its repository's common dir when saved: %q, want %q", failed.Common, common)
	}
	_ = failed.set(loopFailed, "the checks never passed", "failed", nil)
	if out, err := gitMem(e.repo, "worktree", "remove", "--force", wt); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	top := e.brief("Top")
	e.tick()
	e.tick()
	if it := backlogFind(t, top.ID); e.starts() != 0 || it == nil || !strings.Contains(it.Held, "failed") {
		t.Fatalf("with the failed loop's worktree removed: %d starts, card %+v", e.starts(), it)
	}
	// A run from before the common dir was recorded, whose checkout cannot be read: not known,
	// and not remembered as anything, so it is found once git can answer.
	later := filepath.Join(t.TempDir(), "later")
	old := &loopRun{ID: "old001", Repo: later}
	if got := runCommonDir(old); got != "" {
		t.Fatalf("an unreadable checkout resolved to %q", got)
	}
	if out, err := gitMem(e.repo, "worktree", "add", "-q", "-b", "feat/later", later, "main"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got := runCommonDir(old); got != common {
		t.Fatalf("a failed resolution was kept: %q, want %q", got, common)
	}
}

// 2. An item's session and its checkout are bound together: a loop is never handed to a session
// working somewhere else.
func TestLoopBacklogBindsASessionOnlyInItsCheckout(t *testing.T) {
	main, elsewhere := backlogEnv(t)
	var fail error
	loops, _ := standInStarts(t, &fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	wt := worktreeOf(t, main, "feat/export")
	one := backlogSession(t, main) // a session working in the main checkout

	// Added for another checkout: that checkout, and no session.
	far := backlogAddItem(t, "--title", "For the worktree", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", wt)
	advice := "run `ptln loop backlog start " + far.ID + "` from a session in " + wt
	if far.Checkout != wt || far.Session != nil || far.AddedBy != "session" {
		t.Fatalf("added with --repo from a session elsewhere: checkout %q, session %+v", far.Checkout, far.Session)
	}
	if out, _ := backlogRun("ls"); !strings.Contains(out, advice) {
		t.Errorf("ls does not say how it gets a session:\n%s", out)
	}
	if rows := tabWithBacklog(nil); len(rows) != 1 || !strings.Contains(rows[0].Note, advice) {
		t.Errorf("the card does not say how it gets a session: %+v", rows)
	}
	if _, _, err := backlogStart(far.ID, nil, ""); err == nil || !strings.Contains(err.Error(), "no session is bound to it; "+advice) || len(*loops) != 0 {
		t.Fatalf("s on an item with no session: %v", err)
	}
	// Added where the session works: that session.
	near := backlogAddItem(t, "--title", "Here", "--idea", "x")
	if near.Session == nil || near.Session.Checkout != main || near.Checkout != main {
		t.Fatalf("added in the session's own checkout: %+v", near)
	}

	// A brief attached from outside the repository changes neither the session nor the checkout.
	t.Chdir(elsewhere)
	if _, err := backlogRun("edit", far.ID, "--brief", backlogFile(t, "b2.md", batchBrief("Second try", "Do it.")), "--checks", "true"); err != nil {
		t.Fatal(err)
	}
	if it := backlogFind(t, far.ID); it.Session != nil || it.Checkout != wt || it.Branch != "feat/export" || !strings.Contains(it.Briefs[0], "Second try") {
		t.Fatalf("a brief attached from elsewhere re-bound half the item: %+v", it)
	}
	t.Chdir(main)
	// Attached from a session in a checkout of the repository: both, together.
	if _, err := backlogRun("edit", near.ID, "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true"); err != nil {
		t.Fatal(err)
	}
	t.Chdir(wt)
	t.Setenv("PARTYLINE_SESSION_KEY", "session-two")
	if _, err := backlogRun("edit", near.ID, "--brief", backlogFile(t, "b.md", goodBrief)); err != nil {
		t.Fatal(err)
	}
	if it := backlogFind(t, near.ID); it.Session == nil || it.Session.Keys[0] != "session-two" || it.Session.Checkout != wt || it.Checkout != wt || it.Branch != "feat/export" {
		t.Fatalf("a brief attached by a session in the worktree: %+v", it)
	}

	// A binding that disagrees with the checkout (an older file, a hand edit) is refused at start.
	if err := backlogEdit(near.ID, func(it *backlogItem) error { s := one; it.Session = &s; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := backlogStart(near.ID, nil, ""); err == nil || !strings.Contains(err.Error(), "works in another checkout") || len(*loops) != 0 {
		t.Fatalf("a loop was handed to a session in another checkout: %v", err)
	}
	// The session that sits in the item's checkout gets it.
	two := callingSession()
	if _, _, err := backlogStart(far.ID, &two, wt); err != nil || len(*loops) != 1 || (*loops)[0].dir != wt || (*loops)[0].who.Checkout != wt || (*loops)[0].who.Keys[0] != "session-two" {
		t.Fatalf("a session in the item's checkout: %v %+v", err, *loops)
	}
}

// 3. The next item for a checkout waits while the work before it there is done and not merged.
func TestLoopBacklogWaitsForTheBranchBeforeIt(t *testing.T) {
	t.Run("a single loop at pr_ready with no pull request recorded", func(t *testing.T) {
		e := newAutoEnv(t)
		commitIn(t, e.repo, "export.go") // the loop's work, on backlog-work, not on main
		prev := e.lastLoop(loopPRReady, "")
		top := e.brief("Next")
		e.tick()
		e.tick()
		if it := backlogFind(t, top.ID); e.starts() != 0 || it == nil || it.Held != "waiting for backlog-work to be merged or closed" {
			t.Fatalf("%d starts; the card: %+v", e.starts(), it)
		}
		// Its pull request recorded and merged: the next one starts, whatever the local main says.
		prev.PR = "31"
		_ = prev.save(loopEvent{Type: "pr"})
		e.tick()
		if it := backlogFind(t, top.ID); e.starts() != 0 || !strings.Contains(it.Held, "PR #31") {
			t.Fatalf("with its PR state unknown: %d starts, %+v", e.starts(), it)
		}
		savePRChecks(map[string]prCheck{prChecksKey(prev): {PRState: "open"}})
		e.tick()
		if it := backlogFind(t, top.ID); e.starts() != 0 || !strings.Contains(it.Held, "waiting for backlog-work to be merged or closed (PR #31") {
			t.Fatalf("with its PR open: %d starts, %+v", e.starts(), it)
		}
		savePRChecks(map[string]prCheck{prChecksKey(prev): {PRState: "merged"}})
		e.tick()
		if e.starts() != 1 || backlogFind(t, top.ID) != nil {
			t.Fatalf("with its PR merged: %d starts", e.starts())
		}
	})
	t.Run("a branch with nothing unmerged", func(t *testing.T) {
		e := newAutoEnv(t)
		e.lastLoop(loopPRReady, "")
		top := e.brief("Next")
		e.tick()
		if e.starts() != 1 || backlogFind(t, top.ID) != nil {
			t.Fatalf("%d starts", e.starts())
		}
	})
	t.Run("no loop before it in that checkout", func(t *testing.T) {
		e := newAutoEnv(t)
		commitIn(t, e.repo, "export.go")
		wt := worktreeOf(t, e.repo, "feat/other")
		other := &loopRun{ID: newLoopID(), Repo: wt, State: loopPRReady, Created: time.Now().UTC()}
		_ = other.save(loopEvent{Type: "test"}) // done, in another checkout of the repository
		top := e.brief("First here")
		e.tick()
		if e.starts() != 1 || backlogFind(t, top.ID) != nil {
			t.Fatalf("%d starts", e.starts())
		}
	})
}

// 4. A pull request whose state the watcher's cache no longer holds is asked about, once an hour.
func TestLoopBacklogAsksForAPullRequestItNoLongerKnows(t *testing.T) {
	e := newAutoEnv(t)
	commitIn(t, e.repo, "export.go")
	e.lastLoop(loopPRReady, "44")
	top := e.brief("Next")
	now := time.Now()
	for i := 0; i < 5; i++ {
		backlogAutoTick(now.Add(time.Duration(i) * time.Minute))
	}
	it := backlogFind(t, top.ID)
	if len(e.asked) != 1 || e.starts() != 0 || it == nil || !strings.Contains(it.Held, "not known whether PR #44") || !strings.Contains(it.Held, "ptln loop backlog start "+top.ID) {
		t.Fatalf("asked %v, %d starts; the card: %+v", e.asked, e.starts(), it)
	}
	backlogAutoTick(now.Add(backlogPRAskEvery - time.Minute))
	if len(e.asked) != 1 {
		t.Fatalf("asked again inside the hour: %v", e.asked)
	}
	e.prs["44"] = "merged"
	backlogAutoTick(now.Add(backlogPRAskEvery))
	backlogAutoTick(now.Add(backlogPRAskEvery + 2*time.Second))
	if len(e.asked) != 2 || e.starts() != 1 || backlogFind(t, top.ID) != nil {
		t.Fatalf("after the hour, with gh saying merged: asked %v, %d starts", e.asked, e.starts())
	}
}

// 5, and the watcher/board path through the real start: the loop belongs to the session bound to
// the item, its hooks are checked for that session, and it is told through the run's inbox.
func TestLoopBacklogStartedForARecordedSession(t *testing.T) {
	main, _ := backlogEnv(t)
	realStarts(t)
	who := backlogSession(t, main)
	item := backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true")
	hookless := backlogAddItem(t, "--title", "No hooks", "--brief", backlogFile(t, "b.md", batchBrief("No hooks", "x")), "--checks", "true")
	// The same session as the hooks check sees a Claude one: no partyline hook in its command.
	if err := backlogEdit(hookless.ID, func(it *backlogItem) error { it.Session.Engine = "claude"; return nil }); err != nil {
		t.Fatal(err)
	}
	notASession(t)

	// The real liveness check: this pid with its real start time, and neither alone.
	if !sessionAlive(who) {
		t.Fatal("the recorded session's own process is not seen as alive")
	}
	for name, s := range map[string]loopSession{
		"another start time": {Keys: who.Keys, PID: who.PID, Started: "Thu Jan  1 00:00:00 1970"},
		"no such process":    {Keys: who.Keys, PID: 1 << 22, Started: who.Started},
		"no identity":        {PID: who.PID, Started: who.Started},
		"nothing recorded":   {Keys: who.Keys},
	} {
		if sessionAlive(s) {
			t.Errorf("%s: seen as alive", name)
		}
	}

	if _, _, err := backlogStart(hookless.ID, nil, ""); err == nil || !strings.Contains(err.Error(), "no partyline hooks") || !strings.Contains(backlogFind(t, hookless.ID).Reason, "no partyline hooks") {
		t.Fatalf("the hooks check did not run against the recorded session: %v", err)
	}
	run, said, err := backlogStart(item.ID, nil, "")
	if err != nil || run == nil {
		t.Fatalf("the real start for a recorded session: %v", err)
	}
	stored, _ := loadLoopRun(run.ID)
	if stored.State != loopAwaiting || !reflect.DeepEqual(stored.Session, who.Keys) || stored.SessionEngine != "codex" || stored.SessionPID != who.PID || stored.Repo != main || latestBrief(stored) != goodBrief {
		t.Fatalf("the run: %+v", stored)
	}
	if !loopPending(run.ID) {
		t.Fatal("nothing was posted to the run's inbox for its session")
	}
	if !strings.Contains(said, "started "+item.ID+" as loop "+run.ID) || !strings.Contains(said, "woken") || !strings.Contains(stored.Note, "started from the backlog") {
		t.Errorf("said %q, note %q", said, stored.Note)
	}
	if got := loopStopReason(who.Keys); !strings.Contains(got, "Backlog item "+item.ID) || !strings.Contains(got, "loop "+run.ID+" started") {
		t.Errorf("the session's hook was handed: %q", got)
	}

	// A Claude session is not woken for it: the person is told it waits to be picked up.
	_ = stored.set(loopStopped, "test", "stopped", nil)
	claude := backlogAddItemAs(t, main, who, "For Claude")
	if err := backlogEdit(claude.ID, func(it *backlogItem) error { it.Session.Engine = "claude"; return nil }); err != nil {
		t.Fatal(err)
	}
	backlogStartLoop = func(dir string, s loopSession, f loopFlags) (*loopRun, string, error) {
		r := &loopRun{ID: newLoopID(), Repo: dir, Session: s.Keys, SessionEngine: s.Engine, Created: time.Now().UTC()}
		return r, "loop " + r.ID + " started.", r.set(loopAwaiting, "brief 1 waiting for approval", "started", nil)
	}
	t.Cleanup(func() { backlogStartLoop = startLoop })
	run, said, err = backlogStart(claude.ID, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	stored, _ = loadLoopRun(run.ID)
	want := "waiting for the session in " + main + " to pick it up"
	if !strings.Contains(said, want) || !strings.Contains(stored.Note, want) || !loopPending(run.ID) {
		t.Errorf("for a Claude session: said %q, note %q", said, stored.Note)
	}
}

// backlogAddItemAs stores a brief item bound to who in dir, without the command.
func backlogAddItemAs(t *testing.T, dir string, who loopSession, title string) backlogItem {
	t.Helper()
	repo, checkout, branch, err := backlogPlace(dir)
	if err != nil {
		t.Fatal(err)
	}
	bound := who
	bound.Checkout = checkout
	it, err := backlogAdd(backlogItem{Repo: repo, Checkout: checkout, Branch: branch, Title: title, Kind: backlogBrief, Briefs: []string{batchBrief(title, "Do it.")}, Checks: []string{"true"}, AddedBy: "session", Session: &bound})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// 6 and 15. A caller that is no engine session changes nothing; an idea nobody was asked to write
// does not say it is being written.
func TestLoopBacklogARefusedCallerChangesNothing(t *testing.T) {
	main, _ := backlogEnv(t)
	var fail error
	loops, _ := standInStarts(t, &fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	who := backlogSession(t, main)
	item := backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true")
	idea := backlogAddItem(t, "--title", "Later", "--idea", "x")
	before := *backlogFind(t, item.ID)

	notASession(t)
	if _, err := backlogRun("start", item.ID); err == nil || !strings.Contains(err.Error(), "no session identity") {
		t.Fatalf("`backlog start` from a plain shell: %v", err)
	}
	// A shell pane inside tmux has a pane identity and still is no engine session.
	t.Setenv("TMUX_PANE", "%9")
	if _, err := backlogRun("start", item.ID); err == nil || !strings.Contains(err.Error(), "no supported engine session") {
		t.Fatalf("`backlog start` from a shell pane: %v", err)
	}
	if after := backlogFind(t, item.ID); !reflect.DeepEqual(before, *after) || len(*loops) != 0 {
		t.Fatalf("a refused caller changed the item:\n%+v\n%+v", before, *after)
	}
	if !reflect.DeepEqual(*backlogFind(t, item.ID).Session, who) {
		t.Fatal("the item's session was overwritten")
	}
	// The board's s on an idea, and the command from a plain shell: nobody has the prompt.
	t.Setenv("TMUX_PANE", "")
	if _, said, err := backlogStart(idea.ID, nil, ""); err != nil || !strings.Contains(said, "ptln loop backlog start "+idea.ID) || backlogFind(t, idea.ID).Status != "" {
		t.Fatalf("s on an idea: %q %v, status %q", said, err, backlogFind(t, idea.ID).Status)
	}
	if said, err := backlogRun("start", idea.ID); err != nil || !strings.Contains(said, loopBriefTemplate) || backlogFind(t, idea.ID).state() != "waiting" {
		t.Fatalf("an idea from a plain shell: %v, state %q", err, backlogFind(t, idea.ID).state())
	}
}

// 7 and 12. The allowance is read for the account the bound session runs on, for every engine the
// loop uses, each set of accounts read once a minute.
func TestLoopBacklogAllowanceAccounts(t *testing.T) {
	backlogEnv(t)
	session := func(engine, home string) *loopSession {
		return &loopSession{Keys: []string{"session-one"}, Engine: engine, AccountHome: home}
	}
	chosen := loopSettings{Builder: []string{"claude:sonnet:medium"}, Reviewers: [][]string{{"codex:gpt-5:low"}}}
	batch := backlogItem{Kind: backlogBatch, Briefs: []string{"a", "b"}, Session: session("claude", "/accounts/claude-work")}
	accounts, unreadable := backlogAccounts(batch, chosen)
	if want := []limitAccount{{"claude", "/accounts/claude-work"}, {"codex", configHome("codex")}}; !reflect.DeepEqual(accounts, want) || len(unreadable) != 0 {
		t.Fatalf("the session's own account home is not used: %+v %v", accounts, unreadable)
	}
	// A batch with no builder named is built by the session's engine.
	noBuilder := loopSettings{Reviewers: [][]string{{"claude:sonnet:high"}}}
	batch.Session = session("codex", "/accounts/codex-two")
	if accounts, _ := backlogAccounts(batch, noBuilder); !reflect.DeepEqual(accounts, []limitAccount{{"claude", configHome("claude")}, {"codex", "/accounts/codex-two"}}) {
		t.Fatalf("a batch with no builder in the settings: %+v", accounts)
	}
	// An engine with no reading is said, not dropped.
	brief := backlogItem{Kind: backlogBrief, Briefs: []string{"a"}, Session: session("gemini", "")}
	if err := saveSettings(chosen); err != nil {
		t.Fatal(err)
	}
	old, oldRead := backlogQuota, backlogReadQuota
	t.Cleanup(func() { backlogQuota, backlogReadQuota = old, oldRead })
	backlogQuota = func(accounts []limitAccount, _ time.Time) menuQuota { return readings(80, 80, 80, 80) }
	if hold, note := backlogAllowance(brief, time.Now()); hold != "" || note != "allowance not known for gemini" {
		t.Fatalf("an engine with no reading: hold %q, note %q", hold, note)
	}

	// Two sets of accounts, as two repositories have, do not push each other out of the cache.
	backlogQuota = old
	reads := 0
	backlogReadQuota = func(accounts []limitAccount) menuQuota { reads++; return nil }
	now := time.Now()
	a, b := []limitAccount{{"claude", "/accounts/a"}}, []limitAccount{{"codex", "/accounts/b"}}
	for i := 0; i < 4; i++ {
		backlogQuota(a, now.Add(time.Duration(i)*time.Second))
		backlogQuota(b, now.Add(time.Duration(i)*time.Second))
	}
	if reads != 2 {
		t.Fatalf("%d readings for two sets of accounts inside a minute, want 2", reads)
	}
	backlogQuota(a, now.Add(backlogQuotaEvery))
	if reads != 3 {
		t.Fatalf("%d readings after the minute, want 3", reads)
	}
}

// 8, 13 and 14. What a hand-edited or newer backlog file can hold does not take the watcher down,
// reach the terminal raw, vanish from the board, or get lost on the next write.
func TestLoopBacklogFileItCannotTrust(t *testing.T) {
	main, _ := backlogEnv(t)
	var fail error
	loops, _ := standInStarts(t, &fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	who := backlogSession(t, main)
	repo, checkout, branch, _ := backlogPlace(main)
	write := func(body string) {
		t.Helper()
		if err := os.MkdirAll(loopsDir(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(backlogPath(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	item := func(extra string) string {
		s, _ := json.Marshal(who)
		return `{"id":"b1b1b1","repo":` + jsonString(repo) + `,"checkout":` + jsonString(checkout) + `,"branch":` + jsonString(branch) + `,"title":"Hand made","added_by":"session","order":1,"checks":["true"],"session":` + string(s) + `,` + extra + `}`
	}

	// A brief item with no brief: the tick that would start it does not panic; the card says why.
	write(`{"items":[` + item(`"kind":"brief"`) + `],"auto":{` + jsonString(repo) + `:true}}`)
	backlogAutoTick(time.Now())
	it := backlogFind(t, "b1b1b1")
	if it == nil || !strings.HasPrefix(it.Reason, backlogInvalid) || !strings.Contains(it.Reason, "holds 0") || len(*loops) != 0 {
		t.Fatalf("an item with no brief: %+v", it)
	}
	if _, _, err := backlogStart("b1b1b1", nil, ""); err == nil || !strings.Contains(err.Error(), backlogInvalid) {
		t.Fatalf("starting it: %v", err)
	}
	for _, kind := range []string{`"kind":"batch","briefs":["only one"]`, `"kind":"sprint"`} {
		write(`{"items":[` + item(kind) + `]}`)
		if it := backlogFind(t, "b1b1b1"); !strings.HasPrefix(it.Reason, backlogInvalid) {
			t.Errorf("%s was taken as valid: %+v", kind, it)
		}
	}
	// A start path that panics is the tick's problem, not the watcher's.
	write(`{"items":[` + item(`"kind":"brief","briefs":[`+jsonString(goodBrief)+`]`) + `],"auto":{` + jsonString(repo) + `:true}}`)
	if it := backlogFind(t, "b1b1b1"); it.Reason != "" {
		t.Fatalf("a valid item kept an invalid item's reason: %+v", it)
	}
	backlogStartLoop = func(string, loopSession, loopFlags) (*loopRun, string, error) { panic("boom") }
	backlogAutoTick(time.Now()) // must return

	// Members this build has no name for survive a write, on the file and on an item.
	write(`{"web_order":{"x":[3,1,2]},"items":[` + item(`"kind":"idea","pinned":true,"labels":["a","b"]`) + `]}`)
	if _, err := backlogRun("edit", "b1b1b1", "--title", "Renamed"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(backlogPath())
	var kept struct {
		WebOrder map[string][]int `json:"web_order"`
		Items    []struct {
			Title  string
			Pinned bool
			Labels []string
		}
	}
	if err := json.Unmarshal(raw, &kept); err != nil || len(kept.WebOrder["x"]) != 3 || len(kept.Items) != 1 || kept.Items[0].Title != "Renamed" || !kept.Items[0].Pinned || len(kept.Items[0].Labels) != 2 {
		t.Fatalf("unknown members were lost on write (%v):\n%s", err, raw)
	}

	// An id and a kind from the file never reach the terminal raw.
	write(`{"items":[{"id":"b\u001b[2J1","repo":` + jsonString(repo) + `,"title":"t","kind":"we\u001b[31mird","added_by":"per\u001b[0mson","order":1}]}`)
	b, _ := loadBacklog()
	id := b.Items[0].ID
	out, _ := backlogRun("ls")
	m := newTabModel(tabActions{rows: tabBoardRows, detail: tabDetailText, now: time.Now, backlog: tabBacklogStore()})
	m.col = tabBacklog
	m.selectCard()
	m = tabKey(m, "d")
	for what, text := range map[string]string{"ls": out, "the open card": tabDetailText(tabRow{Backlog: id}), "the delete confirmation": m.deleteNote, "the board": gateANSI.ReplaceAllString(m.View().Content, "")} {
		if strings.Contains(text, "\x1b") || text == "" {
			t.Errorf("%s carries the file's escape: %q", what, text)
		}
	}

	// A file that cannot be read is said in the column, not shown as an empty one.
	write(`{"items": [`)
	rows := tabWithBacklog(sampleTabRows(time.Now()))
	var card *tabRow
	for i := range rows {
		if rows[i].Section == tabBacklog {
			card = &rows[i]
		}
	}
	if card == nil || !strings.Contains(card.Why, "cannot be read") {
		t.Fatalf("an unreadable backlog shows as: %+v", card)
	}
	m = newTabModel(tabActions{rows: tabBoardRows, detail: tabDetailText, now: time.Now, backlog: tabBacklogStore()})
	nm, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	if plain := gateANSI.ReplaceAllString(nm.(tabModel).View().Content, ""); !strings.Contains(plain, "The backlog cannot be read") || !strings.Contains(plain, "unreadable") {
		t.Errorf("the board:\n%s", plain)
	}
	if text := tabDetailText(*card); !strings.Contains(text, "cannot be read") {
		t.Errorf("the opened card: %q", text)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// 9. A config an item carried is checked before a single loop is made from it.
func TestLoopStartValidatesAStoredConfig(t *testing.T) {
	main, _ := backlogEnv(t)
	realStarts(t)
	who := backlogSession(t, main)
	item := backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true")
	if err := backlogEdit(item.ID, func(it *backlogItem) error {
		it.Config = &loopConfig{Reviewers: [][]string{{"nosuch:acme/secure-large"}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := backlogStart(item.ID, &who, main); err == nil || !strings.Contains(err.Error(), "invalid reviewer") {
		t.Fatalf("a single loop started with an invalid stored config: %v", err)
	}
	if len(loopRuns()) != 0 || backlogFind(t, item.ID) == nil {
		t.Fatal("a run was made from an invalid config")
	}
}

// 10. With no way to tell which branch is the default one, nothing starts.
func TestLoopBacklogRefusesWhenTheDefaultBranchIsNotKnown(t *testing.T) {
	backlogEnv(t)
	var fail error
	loops, _ := standInStarts(t, &fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	dir := initRepo(t)
	for _, args := range [][]string{{"symbolic-ref", "HEAD", "refs/heads/trunk"}, {"commit", "-q", "--allow-empty", "-m", "first"}, {"checkout", "-q", "-b", "work"}} {
		if out, err := gitMem(dir, args...); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	top, _ := gitMem(dir, "rev-parse", "--show-toplevel")
	who := backlogSession(t, top)
	item := backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true")
	if _, _, err := backlogStart(item.ID, &who, top); err == nil || !strings.Contains(err.Error(), "default branch of its repository is not known") || len(*loops) != 0 {
		t.Fatalf("started with no known default branch: %v", err)
	}
	// Once there is one to tell it from, it starts.
	if out, err := gitMem(top, "branch", "main", "trunk"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, _, err := backlogStart(item.ID, &who, top); err != nil || len(*loops) != 1 {
		t.Fatalf("with main known: %v", err)
	}
}

// 11. The tick does not wait for the backlog's lock: a start holds it for as long as it runs.
func TestLoopBacklogTickDoesNotWaitForTheLock(t *testing.T) {
	e := newAutoEnv(t)
	top := e.brief("Top")
	if err := backlogEdit(top.ID, func(it *backlogItem) error { // also something for the recovery step to want
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(loopsDir(), "backlog.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { e.tick(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		t.Fatal("the tick waited for the backlog's lock")
	}
	if e.starts() != 0 || backlogFind(t, top.ID) == nil {
		t.Fatalf("something started while another process held the lock: %d", e.starts())
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	e.tick()
	if e.starts() != 1 {
		t.Fatalf("with the lock free again: %d starts", e.starts())
	}
}

// 16. n never guesses the repository: a filter that names exactly one repository is taken, and
// anything else is asked for.
func TestLoopBoardNewItemAsksForTheRepository(t *testing.T) {
	useTheme(t, "Midnight")
	// Two repositories whose folders are both called "app".
	var repos []string
	for _, parent := range []string{"client", "server"} {
		dir := filepath.Join(t.TempDir(), parent, "app")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := gitMem(dir, "init", "-q"); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		common, err := backlogRepo(dir)
		if err != nil {
			t.Fatal(err)
		}
		repos = append(repos, common)
	}
	boardBacklog(t,
		backlogItem{ID: "b10001", Repo: repos[0], Title: "Client side", Kind: backlogIdea, Order: 1},
		backlogItem{ID: "b20001", Repo: repos[1], Title: "Server side", Kind: backlogIdea, Order: 1},
		backlogItem{ID: "b30001", Repo: "/work/solo/.git", Title: "Alone", Kind: backlogIdea, Order: 1})
	typed := func(m tabModel, s string) tabModel {
		for _, r := range s {
			m = tabKey(m, string(r))
		}
		return m
	}
	board := func(filter string) tabModel {
		m := newTabModel(tabActions{rows: tabBoardRows, detail: tabDetailText, now: time.Now, backlog: tabBacklogStore()})
		m.repo = filter
		m.load()
		m.col = tabBacklog
		m.selectCard()
		return m
	}
	count := func(repo string) int {
		b, _ := loadBacklog()
		return len(b.sorted(repo))
	}

	// One repository of that name: taken, no question.
	m := tabKey(board("solo"), "n")
	if m.entry == nil || m.entry.askRepo {
		t.Fatalf("a filter naming one repository still asks: %+v", m.entry)
	}
	m = tabKey(tabKey(typed(m, "Second"), "enter"), "enter")
	if count("/work/solo/.git") != 2 {
		t.Fatalf("n under a filter naming one repository: %q", m.deleteNote)
	}

	// Two of that name, and no filter at all: asked, and nothing is added until it is answered.
	for _, filter := range []string{"app", ""} {
		m = tabKey(board(filter), "n")
		if m.entry == nil || !m.entry.askRepo || !strings.Contains(strings.Join(m.boardFooter(), " "), "repository folder") {
			t.Fatalf("filter %q: n did not ask for the repository: %+v", filter, m.entry)
		}
		m = tabKey(typed(m, t.TempDir()), "enter")
		if m.entry == nil || !m.entry.askRepo || !strings.Contains(m.entry.line(), "not a repository") {
			t.Fatalf("filter %q: a folder that is no repository was taken", filter)
		}
		m = tabKey(m, "esc")
	}
	if count(repos[0]) != 1 || count(repos[1]) != 1 {
		t.Fatal("n guessed a repository")
	}
	m = tabKey(board("app"), "n")
	m = tabKey(typed(m, filepath.Dir(repos[1])), "enter")
	m = tabKey(tabKey(typed(tabKey(typed(m, "For the server"), "enter"), "x"), "enter"), "esc")
	if count(repos[1]) != 2 || count(repos[0]) != 1 {
		t.Fatalf("the item did not go to the repository that was named: %q", m.deleteNote)
	}
}
