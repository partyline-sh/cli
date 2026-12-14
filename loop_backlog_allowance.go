package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// The allowance stop for automatic starts: the next item does not start by itself while an
// account for one of its loop's models has little of its weekly or 5-hour allowance left. The
// readings are the ones the ctrl-\ menu shows (readMenuQuota). An account with no reading does
// not block; the card says its allowance is not known.

// backlogAutoMinLeft is the default percentage; `usage_auto_min_left` in the settings changes it.
const backlogAutoMinLeft = 15

// backlogQuotaEvery is how often the readings are read for the tick: a codex reading scans that
// account's session files.
const backlogQuotaEvery = time.Minute

type backlogQuotaRead struct {
	at   time.Time
	read menuQuota
}

// backlogQuotaCache is the last reading for each set of accounts: two repositories whose loops use
// different accounts each keep their own.
var backlogQuotaCache = struct {
	sync.Mutex
	by map[string]backlogQuotaRead
}{by: map[string]backlogQuotaRead{}}

// backlogQuota reads the accounts' allowances; a variable so tests give the readings.
var backlogQuota = func(accounts []limitAccount, now time.Time) menuQuota {
	c := &backlogQuotaCache
	c.Lock()
	defer c.Unlock()
	key := fmt.Sprint(accounts)
	if last, ok := c.by[key]; ok && now.Sub(last.at) < backlogQuotaEvery && !now.Before(last.at) {
		return last.read
	}
	c.by[key] = backlogQuotaRead{now, backlogReadQuota(accounts)}
	return c.by[key].read
}

// backlogReadQuota is the reading itself, the one the ctrl-\ menu shows.
var backlogReadQuota = readMenuQuota

// backlogAllowance holds an item when an account for one of its loop's models is under the set
// share of an allowance, and notes the accounts whose allowance is not known: one with no reading,
// and an engine partyline has no way to read an allowance for.
func backlogAllowance(it backlogItem, now time.Time) (hold, note string) {
	return backlogAllowanceFor(it, nil, now)
}

// backlogAllowanceFor is backlogAllowance when a session is about to be opened for the item on
// the account launch: that account is checked, with the loop's configured models. The item's
// recorded session, which is gone, is not.
func backlogAllowanceFor(it backlogItem, launch *limitAccount, now time.Time) (hold, note string) {
	s, _ := loadSettings()
	min := backlogAutoMinLeft
	if s.UsageAutoMinLeft != nil {
		min = *s.UsageAutoMinLeft
	}
	if launch != nil {
		it.Session = &loopSession{Engine: launch.Engine, AccountHome: launch.Home}
	}
	accounts, unknown := backlogAccounts(it, s)
	if launch != nil && !slices.Contains(accounts, *launch) {
		accounts = append(accounts, *launch)
	}
	for _, a := range backlogQuota(accounts, now) {
		known := false
		for _, w := range []struct {
			name string
			win  *quotaWindow
		}{{"weekly", a.Quota.Week}, {"5-hour", a.Quota.Five}} {
			left, ok := quotaRemaining(w.win, now)
			if !ok {
				continue
			}
			known = true
			if left < min && hold == "" {
				hold = fmt.Sprintf("%s has %d%% of its %s allowance left, under %d%%", a.Label, left, w.name, min)
			}
		}
		if !known {
			unknown = append(unknown, a.Label)
		}
	}
	if len(unknown) > 0 {
		note = "allowance not known for " + strings.Join(unknown, ", ")
	}
	return hold, note
}

// backlogAccounts is the accounts an item's loop uses, and the engines among them partyline cannot
// read an allowance for. The bound session's engine is read from the account the session itself
// runs on (its CLAUDE_CONFIG_DIR or CODEX_HOME, recorded when it was bound), not the watcher's.
func backlogAccounts(it backlogItem, s loopSettings) (accounts []limitAccount, unreadable []string) {
	for _, engine := range backlogEngines(it, s) {
		if accountEnv(engine) == "" {
			unreadable = append(unreadable, engine)
			continue
		}
		home := configHome(engine)
		if it.Session != nil && it.Session.Engine == engine && it.Session.AccountHome != "" {
			home = it.Session.AccountHome
		}
		accounts = append(accounts, limitAccount{engine, home})
	}
	return accounts, unreadable
}

// backlogEngines is the engines an item's loop uses: its config's builder and reviewers, or the
// settings' when it has none of its own, and the session's engine where the session builds: a
// single brief always, and a batch with no builder named (its builder is then the session's engine).
func backlogEngines(it backlogItem, s loopSettings) []string {
	builders, slots := append([]string{}, s.Builder...), s.Reviewers
	if it.Config != nil && !it.Config.isOverlay() {
		builders, slots = configBuilders(it.Config), it.Config.Reviewers
	}
	specs := builders
	for _, slot := range slots {
		specs = append(specs, slot...)
	}
	if it.Session != nil && (it.Kind == backlogBrief || len(builders) == 0) {
		specs = append(specs, it.Session.Engine)
	}
	var out []string
	for _, spec := range specs {
		if engine, _, _ := strings.Cut(spec, ":"); engine != "" && !slices.Contains(out, engine) {
			out = append(out, engine)
		}
	}
	return out
}
