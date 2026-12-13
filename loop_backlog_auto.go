package main

import (
	"fmt"
	"sort"
	"sync"
	"time"
)

// A repository can be set to start its next backlog item by itself when its loop finishes
// (`ptln loop backlog auto on`). It is off unless turned on, because unattended work spends an
// account's allowance. The watcher's tick does it: for each repository with the switch on and no
// loop running, the item at the top starts if it is a brief or a batch and nothing holds it. What
// holds it is written on that card. Nothing here writes a brief, retries a failed start, or starts
// a second loop in a repository.

// backlogAutoTick is the watcher's step: at most one start per repository.
func backlogAutoTick(now time.Time) {
	// The watcher does much else on its tick: nothing in a backlog file takes it down.
	defer func() { _ = recover() }()
	backlogRecoverStarts(now)
	b, err := loadBacklog()
	if err != nil {
		return
	}
	// A session the queue opened, wherever its item now is and whatever the settings now are:
	// the one line when its prompt is idle, or the reason it could not be handed the item.
	for _, it := range b.Items {
		if it.Opened != nil && it.Reason == "" {
			backlogHandoffStep(it, now)
		}
	}
	if b, err = loadBacklog(); err != nil { // as the hand-offs left it
		return
	}
	var repos []string
	for repo, on := range b.Auto {
		if on {
			repos = append(repos, repo)
		}
	}
	sort.Strings(repos)
	for _, repo := range repos {
		items := b.sorted(repo)
		if len(items) == 0 {
			continue
		}
		top := items[0]
		running := backlogLoopRunning(repo)
		hold, note := b.autoEvaluate(top, running, now)
		backlogAutoRecord(repo, top.ID, hold, note)
		if running || hold != "" || b.autoBlocked(top) {
			continue
		}
		backlogAutoStartHead(repo, now)
	}
}

// backlogAutoHold is why the item at the top of its repository's list must not start by itself,
// "" when nothing holds it, and what its card should note either way.
func backlogAutoHold(top backlogItem, now time.Time) (hold, note string) {
	return backlogAutoHoldFor(top, nil, now)
}

// backlogAutoHoldFor is backlogAutoHold with the allowance also checked for launch, the account a
// session is about to be opened on.
func backlogAutoHoldFor(top backlogItem, launch *limitAccount, now time.Time) (hold, note string) {
	if why := backlogLastLoopHolds(top.Repo); why != "" {
		return why, ""
	}
	if why := backlogCheckoutProblem(top); why != "" {
		return why, ""
	}
	if why := backlogBranchHolds(top, now); why != "" {
		return why, ""
	}
	return backlogAllowanceFor(top, launch, now)
}

// runCommonDir is the git common directory of r's repository, "" when it cannot be known. A run
// records it when it is saved; one from before that is asked of git, which answers only while the
// run's checkout exists, and only an answer is kept: a failure is asked again.
func runCommonDir(r *loopRun) string {
	if r.Common != "" {
		return r.Common
	}
	if common, ok := backlogCommonDirs.Load(r.Repo); ok {
		return common.(string)
	}
	common, ok := loopCommonDir(r.Repo)
	if !ok {
		return ""
	}
	backlogCommonDirs.Store(r.Repo, common)
	return common
}

var backlogCommonDirs sync.Map

// backlogLoopRunning: a loop is running in the repository, in any of its checkouts.
func backlogLoopRunning(repo string) bool {
	for _, r := range loopRuns() {
		if r.live() && runCommonDir(r) == repo {
			return true
		}
	}
	return false
}

// backlogLastLoopHolds is why the repository's last loop does not let the next item start: it
// failed or was stopped. A loop the person deleted is no longer the last.
func backlogLastLoopHolds(repo string) string {
	for _, r := range loopRuns() { // newest first
		if runCommonDir(r) != repo {
			continue
		}
		switch r.State {
		case loopFailed:
			return fmt.Sprintf("the last loop here (%s) failed", r.ID)
		case loopStopped:
			return fmt.Sprintf("the last loop here (%s) was stopped", r.ID)
		}
		return ""
	}
	return ""
}

// backlogAutoRecord writes what holds the top item, and its note, on its card, and clears them
// from the rest of the repository's cards. It writes only when something changed.
func backlogAutoRecord(repo, top, hold, note string) {
	b, err := loadBacklog()
	if err != nil {
		return
	}
	stale := func(it backlogItem) bool {
		if it.ID == top {
			return it.Held != hold || it.Note != note
		}
		return it.Held != "" || it.Note != ""
	}
	changed := false
	for _, it := range b.Items {
		changed = changed || it.Repo == repo && stale(it)
	}
	if !changed {
		return
	}
	_ = tryBacklog(func(b *backlog) error {
		for i := range b.Items {
			if it := &b.Items[i]; it.Repo == repo {
				it.Held, it.Note = "", ""
				if it.ID == top {
					it.Held, it.Note = hold, note
				}
			}
		}
		return nil
	})
}

// backlogAutoSet turns the switch on or off for a repository; off also clears what the cards said.
// own says whether the queue opens a session for an item whose own is gone, on the engine named
// ("" for the engine of the session that added the item): each `auto on` states the whole setting,
// so `auto on` alone turns that off.
func backlogAutoSet(repo string, on, own bool, engine string) error {
	return withBacklog(func(b *backlog) error {
		delete(b.Own, repo)
		if on {
			if b.Auto == nil {
				b.Auto = map[string]bool{}
			}
			b.Auto[repo] = true
			if own {
				if b.Own == nil {
					b.Own = map[string]string{}
				}
				b.Own[repo] = engine
			}
			return nil
		}
		delete(b.Auto, repo)
		for i := range b.Items {
			if b.Items[i].Repo == repo {
				b.Items[i].Held, b.Items[i].Note = "", ""
			}
		}
		return nil
	})
}

// autoRepos is the names of the repositories with the switch on, sorted; project narrows it to one.
func (b *backlog) autoRepos(project string) []string {
	var out []string
	for repo, on := range b.Auto {
		if name := commonDirName(repo); on && (project == "" || name == project) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}
