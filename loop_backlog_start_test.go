package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// startCall is what a stand-in for the loop start or batch start path was called with.
type startCall struct {
	dir string
	who loopSession
	f   loopFlags
	was string // the item's status on disk while the start ran
}

// standInStarts replaces both start paths with stand-ins that record their call and return run or
// fail, so no test here starts a loop unless it puts the real path back.
func standInStarts(t *testing.T, fail *error) (loops, batches *[]startCall) {
	t.Helper()
	loops, batches = &[]startCall{}, &[]startCall{}
	stand := func(calls *[]startCall) func(string, loopSession, loopFlags) (*loopRun, string, error) {
		return func(dir string, who loopSession, f loopFlags) (*loopRun, string, error) {
			was := ""
			if b, err := loadBacklog(); err == nil {
				for _, it := range b.Items {
					if len(it.Briefs) > 0 && it.Briefs[0] == f.briefs[0] {
						was = it.Status
					}
				}
			}
			*calls = append(*calls, startCall{dir, who, f, was})
			if *fail != nil {
				return nil, "", *fail
			}
			return &loopRun{ID: fmt.Sprintf("run%03d", len(*calls))}, "started", nil
		}
	}
	oldLoop, oldBatch, alive := backlogStartLoop, backlogStartBatch, sessionAlive
	backlogStartLoop, backlogStartBatch = stand(loops), stand(batches)
	t.Cleanup(func() { backlogStartLoop, backlogStartBatch, sessionAlive = oldLoop, oldBatch, alive })
	return loops, batches
}

func backlogAddItem(t *testing.T, args ...string) backlogItem {
	t.Helper()
	if _, err := backlogRun(append([]string{"add"}, args...)...); err != nil {
		t.Fatal(err)
	}
	items := backlogItems(t)
	newest := items[0]
	for _, it := range items {
		if it.Added.After(newest.Added) {
			newest = it
		}
	}
	return newest
}

func backlogFind(t *testing.T, id string) *backlogItem {
	t.Helper()
	b, err := loadBacklog()
	if err != nil {
		t.Fatal(err)
	}
	return b.find(id)
}

func TestLoopBacklogStartUsesTheLoopStartPath(t *testing.T) {
	t.Run("a brief", func(t *testing.T) {
		alpha, _ := backlogEnv(t)
		var fail error
		loops, batches := standInStarts(t, &fail)
		who := backlogSession(t, alpha)
		first := backlogAddItem(t, "--title", "First", "--idea", "x", "--repo", alpha)
		brief := backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "go vet ./...", "--checks", "go test ./...", "--repo", alpha)
		last := backlogAddItem(t, "--title", "Last", "--idea", "y", "--repo", alpha)
		if brief.AddedBy != "session" || brief.Session == nil || !reflect.DeepEqual(brief.Session.Keys, who.Keys) || brief.Session.Engine != "codex" {
			t.Fatalf("an item added by a session records it: %+v", brief)
		}

		// A start that fails: the item, its place and its text stay; the card has the reason.
		fail = errors.New("the reviewers could not be reached")
		run, _, err := backlogStart(brief.ID, &who, alpha)
		if run != nil || err == nil || err.Error() != fail.Error() || len(*loops) != 1 {
			t.Fatalf("a failed start: run %v, err %v, calls %d", run, err, len(*loops))
		}
		kept := backlogFind(t, brief.ID)
		if kept == nil || kept.Order != brief.Order || kept.Reason != fail.Error() || kept.Status != "" || kept.Briefs[0] != goodBrief || kept.where() != "not started: the reviewers could not be reached" {
			t.Fatalf("after a failed start: %+v", kept)
		}
		if items := backlogItems(t); len(items) != 3 || items[0].ID != first.ID || items[1].ID != brief.ID || items[2].ID != last.ID {
			t.Fatalf("a failed start moved the item: %+v", items)
		}
		if out, _ := backlogRun("ls"); !strings.Contains(out, "not started: the reviewers could not be reached") {
			t.Errorf("ls does not give the reason:\n%s", out)
		}

		// A start that works: the stored brief and checks reach the loop start path, and only then
		// does the item leave.
		fail = nil
		run, said, err := backlogStart(brief.ID, &who, alpha)
		if err != nil || run == nil || said != "started" || len(*loops) != 2 || len(*batches) != 0 {
			t.Fatalf("start: %v %v %q, %d loop calls, %d batch calls", run, err, said, len(*loops), len(*batches))
		}
		call := (*loops)[1]
		if call.f.brief != goodBrief || strings.Join(call.f.checks, "|") != "go vet ./...|go test ./..." || call.dir != alpha || !reflect.DeepEqual(call.who, who) || call.f.review != "claude,codex" || call.f.reviewSet {
			t.Fatalf("the loop start path was called with: %+v", call)
		}
		if call.was != backlogStarting {
			t.Errorf("while its loop started the item was %q, want %q", call.was, backlogStarting)
		}
		if backlogFind(t, brief.ID) != nil || len(backlogItems(t)) != 2 {
			t.Fatal("a started item is still in the backlog")
		}
		if _, _, err := backlogStart(brief.ID, &who, alpha); err == nil {
			t.Fatal("an item started twice")
		}
	})

	t.Run("refused while a loop runs in the repository", func(t *testing.T) {
		alpha, beta := backlogEnv(t)
		var fail error
		loops, batches := standInStarts(t, &fail)
		who := backlogSession(t, alpha)
		brief := backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", alpha)
		batch := backlogAddItem(t, "--title", "Two steps", "--brief", backlogFile(t, "1.md", batchBrief("One", "Do one.")), "--brief", backlogFile(t, "2.md", batchBrief("Two", "Do two.")), "--checks", "true", "--repo", alpha)
		root, _ := gitMem(alpha, "rev-parse", "--show-toplevel")
		running := &loopRun{ID: newLoopID(), Repo: root, State: loopBuilding, Created: time.Now().UTC()}
		if err := running.save(loopEvent{Type: "test"}); err != nil {
			t.Fatal(err)
		}
		// What `ptln loop start` itself says in this repository, from the real start path.
		_, _, want := startLoop(alpha, who, loopFlags{brief: goodBrief, briefs: []string{goodBrief}, checks: []string{"true"}, review: "claude,codex"})
		if want == nil || !strings.Contains(want.Error(), "is already running in this repository") || !strings.Contains(want.Error(), running.ID) {
			t.Fatalf("loop start's own refusal: %v", want)
		}
		for _, it := range []backlogItem{brief, batch} {
			before := *backlogFind(t, it.ID)
			_, _, err := backlogStart(it.ID, &who, alpha)
			if err == nil || err.Error() != want.Error() {
				t.Errorf("%s: refused with %v, want loop start's message %v", it.Kind, err, want)
			}
			if after := backlogFind(t, it.ID); after == nil || !reflect.DeepEqual(before, *after) {
				t.Errorf("%s: a refused start changed the item: %+v", it.Kind, after)
			}
		}
		if len(*loops)+len(*batches) != 0 {
			t.Fatal("the start path ran beside a running loop")
		}
		// From the wrong repository nothing is started and nothing about the item changes.
		if _, _, err := backlogStart(brief.ID, &who, beta); err == nil || !strings.Contains(err.Error(), "start it from a session there") || backlogFind(t, brief.ID).Reason != "" {
			t.Fatalf("started from another checkout: %v", err)
		}
	})

	t.Run("a batch", func(t *testing.T) {
		alpha, _ := backlogEnv(t)
		var fail error
		loops, batches := standInStarts(t, &fail)
		who := backlogSession(t, alpha)
		one, two, three := batchBrief("One", "Do one."), batchBrief("Two", "Do two."), batchBrief("Three", "Do three.")
		config := backlogFile(t, "config.json", `{"reviewers":[["claude:acme/secure-large"],["codex"]],"failover":false}`)
		add := func() backlogItem {
			return backlogAddItem(t, "--title", "Three steps", "--brief", backlogFile(t, "1.md", one), "--brief", backlogFile(t, "2.md", two), "--brief", backlogFile(t, "3.md", three),
				"--checks", "go vet ./...", "--checks", "go test ./...", "--config", config, "--repo", alpha)
		}
		batch := add()
		if _, _, err := backlogStart(batch.ID, &who, alpha); err != nil {
			t.Fatal(err)
		}
		if len(*batches) != 1 || len(*loops) != 0 {
			t.Fatalf("a batch goes to the batch start path: %d batch calls, %d loop calls", len(*batches), len(*loops))
		}
		call := (*batches)[0]
		if !reflect.DeepEqual(call.f.briefs, []string{one, two, three}) || strings.Join(call.f.checks, "|") != "go vet ./...|go test ./..." {
			t.Fatalf("the batch start path got: %+v", call.f)
		}
		if call.f.config == nil || call.f.config.Failover || call.f.config.Reviewers[0][0] != "claude:acme/secure-large" || len(call.f.config.Reviewers) != 2 {
			t.Fatalf("the batch's config: %+v", call.f.config)
		}
		if backlogFind(t, batch.ID) != nil {
			t.Fatal("a started batch is still in the backlog")
		}

		// The real path: createBatch records the batch with every stored brief, for the session.
		// Its reviewers are the test binary's stand-in (spawnBatchReview), so no engine runs.
		backlogStartBatch = startBatch
		t.Setenv("TMUX", "")
		if err := saveSettings(loopSettings{Builder: []string{"claude:sonnet:medium"}, Reviewers: [][]string{{"codex:gpt-5:low"}}}); err != nil {
			t.Fatal(err)
		}
		batch = add()
		run, said, err := backlogStart(batch.ID, &who, alpha)
		if err != nil || run == nil || !strings.Contains(said, "started as loop "+run.ID) {
			t.Fatalf("the real batch start: %v %q", err, said)
		}
		made, err := loadBatch(run.Batch)
		if err != nil || !reflect.DeepEqual(made.Briefs, []string{one, two, three}) || made.Config == nil || made.Config.Reviewers[0][0] != "claude:acme/secure-large" || made.Engine != "codex" {
			t.Fatalf("the batch createBatch recorded: %+v %v", made, err)
		}
		stored, _ := loadLoopRun(run.ID)
		if stored.State != loopBatchRev || !reflect.DeepEqual(stored.Session, who.Keys) || stored.SessionEngine != "codex" || strings.Join(stored.Checks, "|") != "go vet ./...|go test ./..." {
			t.Fatalf("the batch's first run: %+v", stored)
		}
		if backlogFind(t, batch.ID) != nil {
			t.Fatal("the batch exists and its item is still in the backlog")
		}
		// The real single-loop path, the same way: the stored brief is the run's brief.
		_ = stored.set(loopStopped, "test", "stopped", nil)
		_ = withBatch(made.ID, func(b *loopBatch) error { b.Stopped = true; return nil })
		backlogStartLoop = startLoop
		brief := backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", alpha)
		run, _, err = backlogStart(brief.ID, &who, alpha)
		if err != nil || run == nil || run.State != loopAwaiting || latestBrief(run) != goodBrief || backlogFind(t, brief.ID) != nil {
			t.Fatalf("the real loop start: %+v %v", run, err)
		}
	})

	t.Run("an idea needs a brief first", func(t *testing.T) {
		alpha, _ := backlogEnv(t)
		var fail error
		loops, batches := standInStarts(t, &fail)
		who := backlogSession(t, alpha)
		t.Chdir(alpha)
		idea := backlogAddItem(t, "--title", "Export as CSV", "--idea", "one row per ticket")
		said, err := backlogRun("start", idea.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Export as CSV", "one row per ticket", loopBriefTemplate, "ptln loop backlog edit " + idea.ID + " --brief <file>", "cannot hand this to a session", "no model"} {
			if !strings.Contains(said, want) {
				t.Errorf("the prompt for the session lacks %q:\n%s", want, said)
			}
		}
		if it := backlogFind(t, idea.ID); it.Kind != backlogIdea || it.Status != backlogWriting || it.where() != "being written" {
			t.Fatalf("an idea being written: %+v", it)
		}
		// From the board, which is no session: it points at the command and starts nothing.
		if _, said, err := backlogStart(idea.ID, nil, ""); err != nil || !strings.Contains(said, "ptln loop backlog start "+idea.ID) {
			t.Fatalf("s on an idea: %q %v", said, err)
		}
		bad := backlogFile(t, "half.md", "# Export\n## Goal\nonly a goal\n")
		if _, err := backlogRun("edit", idea.ID, "--brief", bad); err == nil {
			t.Fatal("an invalid brief was attached")
		}
		if it := backlogFind(t, idea.ID); it.Kind != backlogIdea || it.Status != backlogWriting {
			t.Fatalf("a refused brief changed the idea: %+v", it)
		}
		if len(*loops)+len(*batches) != 0 {
			t.Fatal("an idea reached the loop start path")
		}
		if _, err := backlogRun("edit", idea.ID, "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "go test ./..."); err != nil {
			t.Fatal(err)
		}
		if it := backlogFind(t, idea.ID); it.Kind != backlogBrief || it.Status != "" || it.where() != "waiting" || it.Order != idea.Order || it.Session == nil {
			t.Fatalf("an idea with its brief attached: %+v", it)
		}
		if _, err := backlogRun("start", idea.ID); err != nil || len(*loops) != 1 || (*loops)[0].f.brief != goodBrief || !reflect.DeepEqual((*loops)[0].who, who) {
			t.Fatalf("the idea's brief did not reach the loop start path: %v %+v", err, *loops)
		}
	})

	t.Run("from the board", func(t *testing.T) {
		alpha, _ := backlogEnv(t)
		var fail error
		loops, _ := standInStarts(t, &fail)
		sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 && s.Keys[0] == "session-one" }
		// Added by the person at a terminal: no session to give its loop to.
		lonely := backlogAddItem(t, "--title", "No session", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", alpha)
		who := backlogSession(t, alpha)
		mine := backlogAddItem(t, "--title", "Mine", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", alpha)
		bare := backlogAddItem(t, "--title", "No checks", "--brief", backlogFile(t, "b.md", goodBrief), "--repo", alpha)
		engineAncestor = func() (int, string) { return 0, "" } // the board is not a session
		t.Setenv("PARTYLINE_SESSION_KEY", "")
		chatAncestorPane = func() string { return "" }

		if _, _, err := backlogStart(lonely.ID, nil, ""); err == nil || !strings.Contains(err.Error(), "ptln loop backlog start "+lonely.ID) || len(*loops) != 0 {
			t.Fatalf("an item with no session started from the board: %v", err)
		}
		if it := backlogFind(t, lonely.ID); it == nil || it.Order != lonely.Order || !strings.Contains(it.Reason, "session") {
			t.Fatalf("the card does not say why: %+v", it)
		}
		if _, _, err := backlogStart(bare.ID, nil, ""); err == nil || !strings.Contains(err.Error(), "--checks") || len(*loops) != 0 || !strings.Contains(backlogFind(t, bare.ID).Reason, "no checks") {
			t.Fatalf("an item with no checks: %v", err)
		}
		run, _, err := backlogStart(mine.ID, nil, "")
		if err != nil || run == nil || len(*loops) != 1 || !reflect.DeepEqual((*loops)[0].who, who) || (*loops)[0].dir != alpha {
			t.Fatalf("s on a card: the loop belongs to the session that added it, in the checkout it was added from: %v %+v", err, *loops)
		}
		// Acting on a card clears its old reason.
		if _, err := backlogRun("edit", bare.ID, "--checks", "true"); err != nil || backlogFind(t, bare.ID).Reason != "" {
			t.Fatalf("giving checks did not clear the reason: %v", err)
		}
	})
}
