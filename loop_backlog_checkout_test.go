package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// worktreeOf adds a worktree of repo on a new branch and returns its path as git reports it.
func worktreeOf(t *testing.T, repo, branch string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "wt")
	for _, args := range [][]string{{"worktree", "add", "-q", "-b", branch, dir, "main"}} {
		if out, err := gitMem(repo, args...); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	top, err := gitMem(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err)
	}
	return top
}

// An item builds in the checkout it was added from, on the branch that checkout had then, and
// nowhere else; each way that is no longer possible refuses the start with the reason on the card.
func TestLoopBacklogStartsInItsOwnCheckout(t *testing.T) {
	setup := func(t *testing.T) (main, wt string, item backlogItem, loops *[]startCall, who loopSession) {
		main, _ = backlogEnv(t)
		var fail error
		loops, _ = standInStarts(t, &fail)
		sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
		wt = worktreeOf(t, main, "feat/export")
		who = backlogSession(t, wt)
		sub := filepath.Join(wt, "cmd", "tool")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		// Added with --repo naming a folder inside the worktree: its checkout is the worktree.
		item = backlogAddItem(t, "--title", "CSV export", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", sub)
		return main, wt, item, loops, who
	}

	t.Run("recorded and shown", func(t *testing.T) {
		main, wt, item, _, _ := setup(t)
		repo, _ := backlogRepo(main)
		if item.Checkout != wt || item.Branch != "feat/export" || item.Repo != repo {
			t.Fatalf("the item records %q on %q in %q; want %q on feat/export in %q", item.Checkout, item.Branch, item.Repo, wt, repo)
		}
		out, _ := backlogRun("ls")
		if !strings.Contains(out, "builds in "+wt+" on feat/export") {
			t.Errorf("ls does not show the checkout and branch:\n%s", out)
		}
		raw, _ := backlogRun("ls", "--json")
		if !strings.Contains(raw, `"checkout": "`+wt+`"`) || !strings.Contains(raw, `"branch": "feat/export"`) {
			t.Errorf("ls --json does not carry the checkout and branch:\n%s", raw)
		}
		if text := tabDetailText(tabRow{Backlog: item.ID}); !strings.Contains(text, "builds in "+wt+" on feat/export") {
			t.Errorf("the opened card does not show where it builds:\n%s", text)
		}
		// An idea's place is the one its brief is attached from.
		idea := backlogAddItem(t, "--title", "Later", "--idea", "x", "--repo", main)
		t.Chdir(wt)
		if _, err := backlogRun("edit", idea.ID, "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true"); err != nil {
			t.Fatal(err)
		}
		if it := backlogFind(t, idea.ID); it.Checkout != wt || it.Branch != "feat/export" {
			t.Fatalf("a brief attached in the worktree: %q on %q", it.Checkout, it.Branch)
		}
		// Adding from the default branch is allowed, and says at once that it cannot start there.
		onBranch(t, main, "main")
		said, err := backlogRun("add", "--title", "From main", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", main)
		if err != nil || !strings.Contains(said, "default branch") {
			t.Fatalf("adding from the default branch: %q %v", said, err)
		}
	})

	t.Run("starts there, from the board and from a session there", func(t *testing.T) {
		main, wt, item, loops, who := setup(t)
		// A session in another checkout of the same repository does not start it, and changes nothing.
		before := *backlogFind(t, item.ID)
		if _, _, err := backlogStart(item.ID, &who, main); err == nil || !strings.Contains(err.Error(), "builds in "+wt) || len(*loops) != 0 || !reflect.DeepEqual(before, *backlogFind(t, item.ID)) {
			t.Fatalf("started from the main checkout: %v", err)
		}
		if _, _, err := backlogStart(item.ID, nil, ""); err != nil || len(*loops) != 1 || (*loops)[0].dir != wt {
			t.Fatalf("s on the card: %v %+v", err, *loops)
		}
		second := backlogAddItem(t, "--title", "Again", "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", wt)
		if _, _, err := backlogStart(second.ID, &who, filepath.Join(wt, "cmd")); err != nil || len(*loops) != 2 || (*loops)[1].dir != wt {
			t.Fatalf("`backlog start` from inside the checkout: %v %+v", err, *loops)
		}
	})

	refusals := []struct {
		name    string
		arrange func(t *testing.T, main, wt string, item backlogItem)
		says    string
	}{
		{"the checkout no longer exists", func(t *testing.T, main, wt string, _ backlogItem) {
			if out, err := gitMem(main, "worktree", "remove", "--force", wt); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}, "no longer exists"},
		{"the folder is no longer that repository's checkout", func(t *testing.T, main, wt string, _ backlogItem) {
			_, _ = gitMem(main, "worktree", "remove", "--force", wt)
			_ = os.MkdirAll(wt, 0o755)
		}, "no longer exists"},
		{"it is on a different branch than recorded", func(t *testing.T, _, wt string, _ backlogItem) {
			onBranch(t, wt, "feat/other")
		}, "is on feat/other, not on feat/export as when it was added"},
		{"it is on no branch", func(t *testing.T, _, wt string, _ backlogItem) {
			if out, err := gitMem(wt, "checkout", "-q", "--detach"); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}, "is on no branch"},
		{"it has uncommitted changes", func(t *testing.T, _, wt string, _ backlogItem) {
			_ = os.WriteFile(filepath.Join(wt, "half-done.txt"), []byte("x\n"), 0o644)
		}, "has uncommitted changes"},
		{"it is the default branch", func(t *testing.T, _, wt string, item backlogItem) {
			// A repository whose default branch is the one this checkout has: origin/HEAD names it.
			if out, err := gitMem(wt, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/feat/export"); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			if out, err := gitMem(wt, "update-ref", "refs/remotes/origin/feat/export", "HEAD"); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		}, "the repository's default branch"},
	}
	for _, c := range refusals {
		t.Run("refused when "+c.name, func(t *testing.T) {
			main, wt, item, loops, who := setup(t)
			below := backlogAddItem(t, "--title", "Below", "--idea", "x", "--repo", main)
			c.arrange(t, main, wt, item)
			for _, caller := range []*loopSession{nil, &who} { // s on the card, then the command
				dir := wt
				if _, err := os.Stat(wt); err != nil {
					dir = main
				}
				_, _, err := backlogStart(item.ID, caller, dir)
				if err == nil || !strings.Contains(err.Error(), c.says) || len(*loops) != 0 {
					t.Fatalf("caller %v: %v, %d starts; want a refusal saying %q", caller != nil, err, len(*loops), c.says)
				}
				kept := backlogFind(t, item.ID)
				if kept == nil || kept.Order != item.Order || !strings.Contains(kept.Reason, c.says) || kept.Status != "" || backlogFind(t, below.ID).Order != below.Order {
					t.Fatalf("the item should stay in place with the reason: %+v", kept)
				}
			}
			if out, _ := backlogRun("ls"); !strings.Contains(out, "not started: ") || !strings.Contains(out, c.says) {
				t.Errorf("ls does not give the reason:\n%s", out)
			}
		})
	}

	t.Run("main and master are default branches wherever origin points", func(t *testing.T) {
		main, _, _, loops, _ := setup(t)
		for _, branch := range []string{"main", "master"} {
			onBranch(t, main, branch)
			it := backlogAddItem(t, "--title", "On "+branch, "--brief", backlogFile(t, "b.md", goodBrief), "--checks", "true", "--repo", main)
			if _, _, err := backlogStart(it.ID, nil, ""); err == nil || !strings.Contains(err.Error(), "is on "+branch+", the repository's default branch") || len(*loops) != 0 {
				t.Fatalf("%s: %v", branch, err)
			}
		}
	})
}

// When the session that added an item is gone the card says what to do, and doing it binds the
// item to the session that starts it. Each item keeps its own session.
func TestLoopBacklogRebindsToTheSessionThatStartsIt(t *testing.T) {
	main, _ := backlogEnv(t)
	var fail error
	loops, _ := standInStarts(t, &fail)
	gone := map[string]bool{}
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 && !gone[s.Keys[0]] }
	one := backlogSession(t, main)
	first := backlogAddItem(t, "--title", "First", "--brief", backlogFile(t, "b.md", batchBrief("First", "Do it.")), "--checks", "true", "--repo", main)
	second := backlogAddItem(t, "--title", "Second", "--brief", backlogFile(t, "b.md", batchBrief("Second", "Do it.")), "--checks", "true", "--repo", main)
	third := backlogAddItem(t, "--title", "Third", "--brief", backlogFile(t, "b.md", batchBrief("Third", "Do it.")), "--checks", "true", "--repo", main)
	if _, err := backlogRun("auto", "on", "--repo", main); err != nil {
		t.Fatal(err)
	}

	gone["session-one"] = true
	backlogAutoTick(time.Now())
	backlogAutoTick(time.Now())
	want := "the session that added it is gone; run `ptln loop backlog start " + first.ID + "` from a session in " + main
	if it := backlogFind(t, first.ID); len(*loops) != 0 || it == nil || it.Reason != want || it.Order != first.Order {
		t.Fatalf("with its session gone: %d starts, card %+v\nwant the reason %q", len(*loops), it, want)
	}
	if out, _ := backlogRun("ls"); !strings.Contains(out, "not started: "+want) {
		t.Errorf("ls does not say what to do:\n%s", out)
	}
	if text := tabDetailText(tabRow{Backlog: first.ID}); !strings.Contains(text, want) {
		t.Errorf("the card does not say what to do:\n%s", text)
	}

	// Another live session, in that checkout, runs the command: the item is its now, and starts.
	t.Setenv("PARTYLINE_SESSION_KEY", "session-two")
	two := callingSession()
	// A start that fails after the re-bind keeps the new session on the item.
	fail = errors.New("the reviewers could not be reached")
	if _, err := backlogRun("start", first.ID); err == nil {
		t.Fatal("the failing start path reported success")
	}
	if it := backlogFind(t, first.ID); it == nil || it.Session == nil || it.Session.Keys[0] != "session-two" || it.Reason != fail.Error() {
		t.Fatalf("after a failed start by the new session: %+v", it)
	}
	fail = nil
	if _, err := backlogRun("start", first.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(*loops); n != 2 || !reflect.DeepEqual((*loops)[1].who, two) || (*loops)[1].who.Keys[0] != "session-two" || backlogFind(t, first.ID) != nil {
		t.Fatalf("the re-bound start: %d calls, %+v", n, *loops)
	}

	// The re-bind was that item's alone: the next ones still belong to the session that added them.
	for _, it := range []backlogItem{second, third} {
		if s := backlogFind(t, it.ID).Session; s == nil || !reflect.DeepEqual(*s, one) {
			t.Fatalf("%s lost its own session: %+v", it.Title, s)
		}
	}
	backlogAutoTick(time.Now())
	if it := backlogFind(t, second.ID); len(*loops) != 2 || it == nil || !strings.Contains(it.Reason, "the session that added it is gone") {
		t.Fatalf("the next item used another item's session: %d calls, %+v", len(*loops), it)
	}
	// With its own session back, a deliberate start uses that one, not the re-bound one.
	gone["session-one"] = false
	if _, _, err := backlogStart(second.ID, nil, ""); err != nil || len(*loops) != 3 || !reflect.DeepEqual((*loops)[2].who, one) {
		t.Fatalf("the second item's start: %v %+v", err, (*loops)[len(*loops)-1].who)
	}
	backlogAutoTick(time.Now())
	if len(*loops) != 4 || !reflect.DeepEqual((*loops)[3].who, one) || !strings.Contains((*loops)[3].f.brief, "# Third") {
		t.Fatalf("the automatic start of the third item: %d calls", len(*loops))
	}
}

// A start cut off between marking the item and creating its loop does not leave the card saying
// "starting" for ever: after backlogStartStale the watcher's tick puts it back, with the reason.
func TestLoopBacklogRecoversAStartThatDidNotComplete(t *testing.T) {
	main, _ := backlogEnv(t)
	var fail error
	loops, _ := standInStarts(t, &fail)
	sessionAlive = func(s loopSession) bool { return len(s.Keys) > 0 }
	backlogSession(t, main)
	first := backlogAddItem(t, "--title", "First", "--brief", backlogFile(t, "b.md", batchBrief("First", "Do it.")), "--checks", "true", "--repo", main)
	cut := backlogAddItem(t, "--title", "Cut off", "--brief", backlogFile(t, "b.md", batchBrief("Cut off", "Do it.")), "--checks", "true", "--repo", main)
	began := time.Now().UTC()
	starting := func(id string) {
		if err := backlogEdit(id, func(it *backlogItem) error {
			it.Status, it.StatusAt, it.Reason = backlogStarting, began, ""
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	starting(cut.ID)

	backlogAutoTick(began.Add(backlogStartStale - time.Second))
	if it := backlogFind(t, cut.ID); it.Status != backlogStarting || it.Reason != "" {
		t.Fatalf("recovered before the interval: %+v", it)
	}
	backlogAutoTick(began.Add(backlogStartStale))
	it := backlogFind(t, cut.ID)
	if it == nil || it.Status != "" || it.Reason != "the last start did not complete" || it.Order != cut.Order || backlogFind(t, first.ID).Order != first.Order {
		t.Fatalf("after the interval: %+v", it)
	}
	if out, _ := backlogRun("ls"); !strings.Contains(out, "the last start did not complete") {
		t.Errorf("ls:\n%s", out)
	}
	if len(*loops) != 0 {
		t.Fatal("recovering started something")
	}
	// The person starts it again, and it starts.
	if _, _, err := backlogStart(cut.ID, nil, ""); err != nil || len(*loops) != 1 || backlogFind(t, cut.ID) != nil {
		t.Fatalf("starting it again: %v", err)
	}

	// Cut off after its loop was created: the loop is the item's, so the item goes instead.
	starting(first.ID)
	made := &loopRun{ID: newLoopID(), Repo: main, State: loopAwaiting, Created: began.Add(time.Second)}
	if err := made.save(loopEvent{Type: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loopFile(made.ID, "brief-1.md"), []byte(first.Briefs[0]), 0o600); err != nil {
		t.Fatal(err)
	}
	backlogAutoTick(began.Add(backlogStartStale))
	if backlogFind(t, first.ID) != nil {
		t.Fatalf("an item whose loop exists is still in the backlog: %+v", backlogFind(t, first.ID))
	}
}
