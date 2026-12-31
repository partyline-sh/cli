package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const loopBaselineMaxAge = 24 * time.Hour

type loopBaselineCache struct {
	Loop   string         `json:"loop"`
	At     time.Time      `json:"at"`
	Result loopCheckRound `json:"result"`
}

// The check environment here is the effective runner, matching runLoopChecksFor:
// an image and its network, or the sandboxed builder / ordinary session host.
func loopBaselineKey(r *loopRun) string {
	repo, err := filepath.EvalSymlinks(r.Repo)
	if err != nil {
		return ""
	}
	head, err := gitLoop(repo, "rev-parse", "HEAD")
	if err != nil || head != r.Base {
		return ""
	}
	// Include staged changes and all untracked files, even those excluded from
	// review snapshots. A dirty tree can neither consume nor publish a baseline.
	status, err := gitLoop(repo, "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil || status != "" {
		return ""
	}
	// Linked worktrees belong to the same repository. Resolve the common
	// directory too, so symlink aliases cannot split its cache.
	common, err := gitLoop(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	common, err = filepath.EvalSymlinks(common)
	if err != nil {
		return ""
	}
	runner, image, network := "session", "", ""
	if r.Config != nil && r.Config.ChecksContainer != "" {
		runner, image, network = "container", r.Config.ChecksContainer, r.Config.ChecksNetwork
		if network == "" {
			network = "none"
		}
	} else if builderDriven(r) {
		runner = "builder"
	}
	inputs, _ := json.Marshal(struct {
		Version                            int
		Repo, Base, Runner, Image, Network string
		Checks                             []string
	}{1, common, r.Base, runner, image, network, r.Checks})
	sum := sha256.Sum256(inputs)
	return hex.EncodeToString(sum[:])
}

func reusableBaseline(r *loopRun, res loopCheckRound) bool {
	if res.Stale || res.Tree == "" || len(res.Checks) != len(r.Checks) || checksEnvProblem(r.Repo, res) != "" {
		return false
	}
	for i, c := range res.Checks {
		if c.Cmd != r.Checks[i] || c.Infra || c.Exit < 0 {
			return false
		}
	}
	return true
}

func runLoopBaselineChecks(r *loopRun, now time.Time) loopCheckRound {
	started := time.Now()
	key := loopBaselineKey(r)
	path := filepath.Join(loopsDir(), "baselines", key+".json")
	if key != "" {
		var cached loopBaselineCache
		b, err := os.ReadFile(path)
		if err == nil && json.Unmarshal(b, &cached) == nil && loopIDPattern.MatchString(cached.Loop) &&
			!cached.At.After(now) && now.Sub(cached.At) < loopBaselineMaxAge && reusableBaseline(r, cached.Result) {
			tree, err := workTreeID(r.Repo)
			if err == nil && tree == cached.Result.Tree && loopBaselineKey(r) == key {
				res := cached.Result
				res.ReusedFrom = cached.Loop
				res.Note = "baseline reused from loop " + cached.Loop
				reviewEvent(r, "baseline_reused", map[string]any{"loop": cached.Loop, "note": res.Note})
				res.WallMS = time.Since(started).Milliseconds()
				return res
			}
		}
	}
	res := runLoopChecksFor(r, r.Checks, loopFile(r.ID, "checks-0.log"))
	res.WallMS = time.Since(started).Milliseconds()
	if key != "" && reusableBaseline(r, res) && loopBaselineKey(r) == key {
		// Timestamp completion, and never refresh the age of a reused result.
		writeBaselineCache(path, loopBaselineCache{Loop: r.ID, At: time.Now().UTC(), Result: res})
	}
	return res
}

// Cache failure is only a missed optimization. Replace whole files so concurrent
// loops can never consume a partially written baseline.
func writeBaselineCache(path string, cached loopBaselineCache) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	b, err := json.Marshal(cached)
	if err != nil {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".baseline-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, werr := f.Write(b)
	if cerr := f.Close(); werr == nil && cerr == nil {
		_ = os.Rename(f.Name(), path)
	}
}
