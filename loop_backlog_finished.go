package main

import (
	"fmt"
	"strconv"
	"sync"
	"time"
)

// When the loop before an item is finished. A loop is done at pr_ready, before any pull request
// exists, and the next item builds in the same checkout on the same branch: started then, its
// commits would land on the branch the previous work is waiting to be merged from. So the next
// item for a checkout waits while the loop that last ran there is done and the checkout's branch
// still has commits the default branch does not, unless that loop's recorded pull request is known
// to be merged or closed. With no loop before it in that checkout there is nothing to wait for.

// backlogBranchHolds is why it must wait for the work before it in its checkout, "" when it need not.
func backlogBranchHolds(it backlogItem, now time.Time) string {
	var prev *loopRun
	for _, r := range loopRuns() { // newest first
		if r.Repo == it.Checkout {
			prev = r
			break
		}
	}
	if prev == nil || prev.State != loopPRReady {
		return "" // failed, stopped and running loops are other rules' (loop_backlog_auto.go)
	}
	waiting := fmt.Sprintf("waiting for %s to be merged or closed", orNone(checkoutBranch(it.Checkout)))
	if prev.PR != "" {
		switch backlogPRState(prev, now) {
		case "merged", "closed":
			return ""
		case "open":
			return fmt.Sprintf("%s (PR #%d of loop %s is open)", waiting, loopPRNumber(prev.PR), prev.ID)
		}
		return fmt.Sprintf("it is not known whether PR #%d of loop %s is merged or closed; to start anyway, %s", loopPRNumber(prev.PR), prev.ID, backlogBindAdvice(it))
	}
	if branchAhead(it.Checkout) {
		return waiting
	}
	return ""
}

// branchAhead: the checkout's branch has commits the default branch does not. When that cannot be
// told it is taken to be so: the item waits rather than building on work nobody has merged.
func branchAhead(checkout string) bool {
	for _, ref := range loopDefaultRefs(checkout) {
		if ref == "" {
			continue
		}
		if _, err := gitMem(checkout, "rev-parse", "--verify", "-q", ref+"^{commit}"); err != nil {
			continue
		}
		out, err := gitMem(checkout, "rev-list", "--count", ref+"..HEAD")
		n, convErr := strconv.Atoi(out)
		return err != nil || convErr != nil || n > 0
	}
	return true
}

// backlogPRAskEvery is how often the queue itself asks about one pull request whose state the
// watcher's cache does not hold: the cache forgets a loop's pull request a week after the loop
// ended (refreshPRChecks), and then nothing else would ever ask.
const backlogPRAskEvery = time.Hour

type backlogPRAnswer struct {
	at    time.Time
	state string
}

var (
	backlogPRAsked sync.Map // prChecksKey → backlogPRAnswer
	// How one pull request is asked about, and how that is kept off the tick; variables so tests
	// need no gh and no waiting.
	backlogAskPR        = ghPRInfo
	backlogInBackground = func(ask func()) { go ask() }
)

// backlogPRState is r's pull request's state: open, merged, closed, or "" when it is not known.
// It reads the watcher's cache; when that has nothing it asks, at most once an hour for one pull
// request and never on the tick itself, and answers with what it last learned.
func backlogPRState(r *loopRun, now time.Time) string {
	key := prChecksKey(r)
	if state := loadPRChecks()[key].PRState; state != "" {
		return state
	}
	last, _ := backlogPRAsked.Load(key)
	answer, asked := last.(backlogPRAnswer)
	if asked && now.Sub(answer.at) < backlogPRAskEvery && !now.Before(answer.at) {
		return answer.state
	}
	backlogPRAsked.Store(key, backlogPRAnswer{at: now, state: answer.state})
	repo, pr := r.Repo, r.PR
	backlogInBackground(func() {
		backlogPRAsked.Store(key, backlogPRAnswer{at: now, state: backlogAskPR(repo, pr).PRState})
	})
	last, _ = backlogPRAsked.Load(key)
	return last.(backlogPRAnswer).state
}
