package main

import "time"

// The head of a repository's list, as the automatic start takes it: selected and evaluated under
// the backlog's lock, so that a move on the page between the tick's read and its start cannot
// start the wrong item.

// backlogAutoBeforeLock runs between the tick's reading of a repository's list and its taking the
// lock to start the head; the tests put a move there.
var backlogAutoBeforeLock = func() {}

// backlogAutoStartHead starts the item at the head of the repository's list as it is under the
// lock. The tick read the list before it had the lock, and a move on the page may have put another
// item first since: the head is selected again here, and every stop condition is evaluated for
// that item. It starts only if nothing holds it; otherwise its own reason goes on its card, the
// item the tick first saw is not started, and no session is opened.
//
// Without waiting for the lock: a start somebody else is running holds it, and the tick comes back
// in two seconds. A failed start is left on the card and not retried.
func backlogAutoStartHead(repo string, now time.Time) {
	backlogAutoBeforeLock()
	_ = tryBacklog(func(b *backlog) error {
		items := b.sorted(repo)
		if len(items) == 0 || !b.Auto[repo] {
			return nil
		}
		head := items[0]
		running := backlogLoopRunning(repo)
		hold, note := b.autoEvaluate(head, running, now)
		for i := range b.Items {
			if it := &b.Items[i]; it.Repo == repo {
				it.Held, it.Note = "", ""
				if it.ID == head.ID {
					it.Held, it.Note = hold, note
				}
			}
		}
		if running || hold != "" || b.autoBlocked(head) {
			return nil
		}
		if b.wantsOwnSession(head) {
			return b.openOwnSession(head.ID, now) // the session it opens starts the item itself
		}
		_, _, _, lockErr := b.start(head.ID, nil, "")
		return lockErr
	})
}

// autoEvaluate is every stop condition for the item at the head of its repository's list: what
// holds it from starting by itself, "" when nothing does, and what its card notes. An item whose
// last start failed is held by that reason, which is already on its card.
func (b *backlog) autoEvaluate(top backlogItem, running bool, now time.Time) (hold, note string) {
	switch {
	case top.Kind == backlogIdea:
		return "needs a brief", "" // nothing writes a brief unattended, and nothing jumps ahead of it
	case b.autoBlocked(top):
		return "", "" // a start that failed stops the queue until the person acts; its card says why
	case running:
		_, note = backlogAllowance(top, now) // not held: its turn has not come
		return "", note
	case b.wantsOwnSession(top):
		return b.ownHold(top, now)
	}
	return backlogAutoHold(top, now)
}

// autoBlocked: the item's last start failed and the queue waits for the person. Not so for one
// that failed only for want of a session, once its repository opens sessions of its own.
func (b *backlog) autoBlocked(top backlogItem) bool {
	if _, own := b.ownEngine(top.Repo); own && top.Cause == backlogCauseNoSession {
		return false
	}
	return top.Reason != ""
}
