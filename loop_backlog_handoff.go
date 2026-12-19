package main

import (
	"fmt"
	"time"
)

// Handing an item to the session the queue opened for it (loop_backlog_own.go).

// backlogHandoffStep is the tick's step for an item whose session is open and has not started it
// yet, wherever the item is in its list. In this order: a line already typed waits for the
// session to start the item, and fails when it does not; an opening older than the limit fails,
// and is never typed into; a pane that is no longer the session that was opened fails; and
// otherwise, once the prompt is idle and empty, the one line is typed. The typing happens under
// the backlog's lock with the pane identified again immediately before it, and the fact is
// written before the line is typed, so a busy or unwritable backlog can never type it twice.
func backlogHandoffStep(it backlogItem, now time.Time) {
	o := *it.Opened
	fail := ""
	switch {
	case !o.Typed.IsZero():
		if now.Sub(o.Typed) < backlogHandoffWait {
			return
		}
		fail = "the session did not start it"
	case now.Sub(o.At) >= backlogHandoffWait:
		fail = fmt.Sprintf("its prompt was not idle and empty within %s", backlogHandoffWait)
		if o.Opening {
			fail = "its tab could not be recorded"
		}
	case o.Opening:
		return // being opened now, under the lock
	case !backlogPaneOurs(o):
		fail = "the session exited"
	case !backlogPaneReady(o.Pane):
		return
	}
	_ = tryBacklog(func(b *backlog) error {
		cur := b.find(it.ID)
		if cur == nil || cur.Opened == nil || cur.Reason != "" || cur.Opened.Key != o.Key || !cur.Opened.Typed.IsZero() && fail == "" {
			return nil
		}
		if fail == "" {
			if !backlogPaneOurs(*cur.Opened) {
				return nil // the next tick says why
			}
			cur.Opened.Typed = now.UTC()
			if err := b.save(); err != nil {
				return err
			}
			if backlogWake(cur.Opened.Pane, backlogHandoffLine(cur.ID)) != nil {
				cur.Opened.Typed = time.Time{} // not typed after all: its prompt changed
			}
			return nil
		}
		cur.Held, cur.Note = "", ""
		cur.Reason = fmt.Sprintf("could not hand the item to its session (%s); %s", fail, backlogBindAdvice(*cur))
		return nil
	})
}
