package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// Starting a backlog item: `ptln loop backlog start <id>` and s on its card. A brief goes through
// the function `ptln loop start` runs and a batch through the one `ptln loop batch start` runs, so
// every rule of those commands holds here, and the item leaves the backlog only once its loop
// exists. An idea cannot become a loop by itself: a session writes its brief first.

// Where an item is. Waiting is the empty status.
const (
	backlogWriting  = "writing"  // an idea whose brief a session is writing
	backlogStarting = "starting" // its loop is being started
)

// The loop start and batch start paths; variables so the tests stand in for them.
var (
	backlogStartLoop  = startLoop
	backlogStartBatch = startBatch
)

// backlogStart starts item id in the checkout recorded on it. caller is the session running the
// command in dir, which must be that checkout: the item is bound to that session, and its loop is
// the session's. From the board and the watcher caller is nil: they are no session, and the loop
// belongs to the session already bound to the item, which must still be open. It returns the run
// that now exists, or for an idea what to do next. A start that is refused or fails leaves the item
// where it was, with the reason on its card.
func backlogStart(id string, caller *loopSession, dir string) (*loopRun, string, error) {
	return backlogStartLocked(withBacklog, id, caller, dir)
}

func backlogStartLocked(lock func(func(b *backlog) error) error, id string, caller *loopSession, dir string) (run *loopRun, said string, err error) {
	lockErr := lock(func(b *backlog) (lockErr error) {
		run, said, err, lockErr = b.start(id, caller, dir)
		return lockErr
	})
	if lockErr != nil {
		return nil, "", lockErr
	}
	return run, said, err
}

// start is backlogStart's work on a backlog whose lock the caller holds. err is why the item did
// not start, which is kept on its card; lockErr is what stops the backlog being written at all.
func (b *backlog) start(id string, caller *loopSession, dir string) (run *loopRun, said string, err, lockErr error) {
	lockErr = func() error {
		it := b.find(id)
		if it == nil {
			return fmt.Errorf("no backlog item %q; `ptln loop backlog ls` lists them", id)
		}
		if wrong := it.invalid(); wrong != "" {
			return errors.New(backlogInvalid + wrong) // loadBacklog put it on the card
		}
		if it.Kind == backlogIdea {
			said = backlogIdeaNext(it, caller)
			return nil
		}
		there := backlogCheckoutThere(*it)
		if caller != nil {
			// Before anything about the item changes: the caller is a session a loop can belong
			// to, and it is working in the item's checkout.
			if err := requireSession(*caller); err != nil {
				return err
			}
			if _, checkout, _, err := backlogPlace(dir); there && (err != nil || checkout != it.Checkout) {
				return fmt.Errorf("backlog item %s builds in %s: start it from a session there", it.ID, it.Checkout)
			}
		}
		if there {
			// Not a failed start: the item's turn has not come. It stays as it is.
			if err := loopAlreadyRunning(it.Checkout); err != nil {
				return err
			}
		}
		refused, cause := backlogCheckoutProblem(*it), ""
		if refused == "" && caller != nil {
			bound := *caller // a session that starts an item takes it over from the one that added it
			bound.Checkout = it.Checkout
			it.Session = &bound
		}
		if refused == "" {
			if refused = backlogSessionProblem(*it); refused != "" {
				cause = backlogCauseNoSession
			}
		}
		if refused != "" {
			it.Status, it.Reason, it.Cause, err = "", refused, cause, errors.New(refused)
			return nil // kept, in its place, with the reason
		}
		it.Status, it.StatusAt, it.Reason, it.Cause = backlogStarting, time.Now().UTC(), "", ""
		if err := b.save(); err != nil { // the card says "starting" while the start runs
			return err
		}
		run, said, err = backlogStartItem(*it, it.Checkout, *it.Session)
		if err != nil {
			it.Status, it.Reason, it.Cause = "", err.Error(), ""
			return nil
		}
		if caller == nil && run != nil {
			said = backlogAnnounce(run, *it, said)
		}
		b.remove(id)
		return nil
	}()
	return run, said, err, lockErr
}

// backlogSessionProblem is why the session bound to it cannot be given its loop, "" when it can:
// a loop belongs to a session that is open and working in the item's checkout.
func backlogSessionProblem(it backlogItem) string {
	switch {
	case it.Session == nil:
		return "no session is bound to it; " + backlogBindAdvice(it)
	case !sessionAlive(*it.Session):
		return "the session that added it is gone; " + backlogBindAdvice(it)
	case it.Session.Checkout != it.Checkout:
		return "the session bound to it works in another checkout; " + backlogBindAdvice(it)
	}
	return ""
}

// backlogAnnounce tells the bound session about a loop it did not start itself (the board or the
// watcher did): the start's own message goes to the run's inbox, where the session's hooks find
// it. It returns what to tell the person. Only a codex session is woken for a loop message
// (loopWakeIdle). A Claude session is woken when a background task of its own exits, and it runs
// no `ptln loop listen` for a loop it has not heard of: it hears of this one through
// `ptln loop backlog listen` (loop_backlog_listen.go) when it keeps that running, and otherwise at
// the end of its turn or with its next prompt. The run's note says which, until its state next
// changes, rather than implying the loop is being built.
func backlogAnnounce(run *loopRun, it backlogItem, said string) string {
	listening := backlogListening(it.Session.Keys)
	_ = loopWriteWakeFile(run.ID, backlogStartMark, []byte(it.ID))
	_ = loopPost(run.ID, fmt.Sprintf("Backlog item %s (%s) was started for this session as loop %s, from the Loops board or by the backlog's automatic start; nobody ran the command here.\n\n%s", it.ID, it.Title, run.ID, said))
	pickup := fmt.Sprintf("waiting for the session in %s to pick it up", it.Checkout)
	switch {
	case it.Session.Engine == "codex":
		pickup = fmt.Sprintf("the codex session in %s is woken to read it when it is idle", it.Checkout)
	case listening: // its `ptln loop backlog listen` exits on this, which wakes it
		pickup = fmt.Sprintf("the session in %s has been told", it.Checkout)
	}
	_ = withRunLock(run.ID, func(r *loopRun) error {
		r.Note = strings.TrimPrefix(r.Note+" · started from the backlog; "+pickup, " · ")
		return r.save(loopEvent{Type: "backlog_started", Note: r.Note, Data: map[string]any{"item": it.ID}})
	})
	return fmt.Sprintf("started %s as loop %s; %s", it.ID, run.ID, pickup)
}

// backlogStartStale is how long an item may say "starting" before the watcher takes it that the
// start never finished. A start holds the backlog's lock while it runs and takes seconds.
const backlogStartStale = 2 * time.Minute

// backlogRecoverStarts is the watcher's step for a start that was cut off (the process died
// between marking the item and creating its loop): the item goes back to waiting, with the reason
// on its card. If the loop was created and only the item's removal was lost, the item goes.
func backlogRecoverStarts(now time.Time) {
	stale := func(it backlogItem) bool {
		return it.Status == backlogStarting && now.Sub(it.StatusAt) >= backlogStartStale
	}
	b, err := loadBacklog()
	if err != nil || !slices.ContainsFunc(b.Items, stale) {
		return
	}
	_ = tryBacklog(func(b *backlog) error { // a start still running holds this lock; the tick comes back
		var keep []backlogItem
		for _, it := range b.Items {
			switch {
			case !stale(it):
			case backlogLoopExists(it):
				continue
			default:
				it.Status, it.Reason, it.Cause = "", "the last start did not complete", ""
			}
			keep = append(keep, it)
		}
		b.Items = keep
		return nil
	})
}

// backlogLoopExists: a loop made from it's own briefs, in its repository, since its start began.
func backlogLoopExists(it backlogItem) bool {
	for _, r := range loopRuns() {
		if r.Created.Before(it.StatusAt.Add(-time.Second)) || runCommonDir(r) != it.Repo {
			continue
		}
		if it.Kind == backlogBatch {
			if b, err := loadBatch(r.Batch); err == nil && slices.Equal(b.Briefs, it.Briefs) {
				return true
			}
		} else if brief, err := os.ReadFile(loopFile(r.ID, "brief-1.md")); r.Batch == "" && err == nil && len(it.Briefs) == 1 && string(brief) == it.Briefs[0] {
			return true
		}
	}
	return false
}

// backlogStartItem hands a brief or a batch, as stored, to the path its command uses.
func backlogStartItem(it backlogItem, dir string, who loopSession) (*loopRun, string, error) {
	if len(it.Checks) == 0 {
		return nil, "", fmt.Errorf("it has no checks; give them with `ptln loop backlog edit %s --checks \"<cmd>\"`", it.ID)
	}
	f := loopFlags{briefs: it.Briefs, brief: it.Briefs[0], checks: it.Checks, review: "claude,codex", config: it.Config}
	if it.Kind == backlogBatch {
		return backlogStartBatch(dir, who, f)
	}
	return backlogStartLoop(dir, who, f)
}

// backlogIdeaNext marks an idea as being written and says how its brief gets written. Partyline
// has no way to hand a prompt to a session that has no loop (a loop's messages go to its own
// session's inbox), and sends an idea's text to no model itself: the command prints the prompt for
// the session that ran it.
func backlogIdeaNext(it *backlogItem, caller *loopSession) string {
	if caller == nil {
		// Nobody was asked to write it: the card does not say it is being written.
		return fmt.Sprintf("an idea needs a brief first: run `ptln loop backlog start %s` in a session in %s, which prints what to write", it.ID, commonDirName(it.Repo))
	}
	if len(caller.Keys) > 0 {
		it.Status, it.Reason, it.Cause = backlogWriting, "", "" // a session has the prompt
	}
	return fmt.Sprintf(`Backlog item %s is an idea, and a loop needs a brief. Partyline cannot hand this to a session by
itself and sends the idea to no model: this is the prompt, for the session that ran the command.

Title: %s
Idea: %s

Write the brief for it in a file, with every section of this template:

%s
Then attach it, with the checks the loop will run:

  ptln loop backlog edit %s --brief <file> --checks "<cmd>"

That makes it a brief item. Start it with: ptln loop backlog start %s
`, it.ID, termSafe(it.Title), termSafeLines(it.Idea), loopBriefTemplate, it.ID, it.ID)
}
