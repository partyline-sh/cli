package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// The CI state of each Done card's PR. The watcher asks gh in the background and caches the answer
// in ~/.partyline; the Loops board only reads the cache, so it never waits on the network.

// prChecksEvery is how often the watcher asks gh about one PR.
const prChecksEvery = 2 * time.Minute

// prChecksTimeout bounds one `gh pr checks`; a hung network call must not hold the refresh.
const prChecksTimeout = 30 * time.Second

// prCheck is one PR's cached CI state: "pass", "fail", "pending", or "" when gh could not say.
type prCheck struct {
	PRState string    `json:"pr_state,omitempty"` // open, closed, merged; independent of the loop result
	State   string    `json:"state"`
	At      time.Time `json:"at"`
}

func prChecksPath() string { return filepath.Join(loopsDir(), "pr-checks.json") }

// prChecksKey identifies a PR across runs: a bare number only means something in its repository.
func prChecksKey(r *loopRun) string { return r.Repo + "\x00" + r.PR }

func loadPRChecks() map[string]prCheck {
	out := map[string]prCheck{}
	if b, err := os.ReadFile(prChecksPath()); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func savePRChecks(c map[string]prCheck) {
	_ = os.MkdirAll(loopsDir(), 0o700)
	b, _ := json.MarshalIndent(c, "", "  ")
	tmp := prChecksPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, prChecksPath())
	}
}

// cachedPRCheck is what the board shows for a run's PR; it never runs gh.
func cachedPRCheck(r *loopRun) string {
	if r.PR == "" {
		return ""
	}
	return loadPRChecks()[prChecksKey(r)].State
}

var prChecksBusy atomic.Bool

// refreshPRChecksInBackground is the watcher's tick step: it starts a refresh unless one is
// still running, so the tick and its heartbeat never wait on gh.
func refreshPRChecksInBackground() {
	if !prChecksBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer prChecksBusy.Store(false)
		refreshPRChecks(time.Now())
	}()
}

// refreshPRChecks asks gh about each Done card's PR whose cached state is older than prChecksEvery,
// and forgets PRs that are no longer on the board.
func refreshPRChecks(now time.Time) {
	cache := loadPRChecks()
	keep := map[string]prCheck{}
	changed := false
	for _, r := range loopRuns() {
		if r.PR == "" || r.State != loopPRReady || now.Sub(tabLastChange(r)) > tabDoneFor {
			continue
		}
		k := prChecksKey(r)
		c, ok := cache[k]
		if !ok || now.Sub(c.At) >= prChecksEvery {
			c = ghPRInfo(r.Repo, r.PR)
			c.At, changed = now, true
		}
		keep[k] = c
	}
	if changed || len(keep) != len(cache) {
		savePRChecks(keep)
	}
}

// One background request provides both PR lifecycle and checks. Rendering only
// reads this cache and never treats a completed loop as an open pull request.
func ghPRInfo(dir, pr string) prCheck {
	ctx, cancel := context.WithTimeout(context.Background(), prChecksTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "pr", "view", pr, "--json", "state,statusCheckRollup")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return prCheck{}
	}
	var result struct {
		State             string
		StatusCheckRollup []struct{ Status, Conclusion, State string }
	}
	if json.Unmarshal(out, &result) != nil {
		return prCheck{}
	}
	v := prCheck{}
	switch result.State {
	case "OPEN", "CLOSED", "MERGED":
		v.PRState = strings.ToLower(result.State)
	}
	if len(result.StatusCheckRollup) > 0 {
		v.State = "pass"
	}
	for _, check := range result.StatusCheckRollup {
		switch strings.ToUpper(check.Conclusion + check.State) {
		case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED":
			v.State = "fail"
			return v
		}
		if check.State == "PENDING" || check.State == "EXPECTED" || check.Status != "" && check.Status != "COMPLETED" {
			v.State = "pending"
		}
	}
	return v
}
