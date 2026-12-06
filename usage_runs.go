package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// What the tokens were for, from partyline's own records: each loop's usage.jsonl and review files
// (loopUsages) give builder, reviewer, arbiter and decider runs; a job run's activity summary gives
// the job's. A source here is one loop or one job run, and its rows are replaced whenever its
// records change. A record that is later deleted leaves its rows, and its id, in the index.
//
// A loop's builders, reviewers, arbiter and decider leave no history file (they run with
// --no-session-persistence or --ephemeral), and its builder and arbiter contractors run in the
// repository root, where the person's own sessions run too. So no history file is ever left out on
// account of a loop: the loop's record is the only place its runs are counted.

const (
	usageKindLoopBuilder  = "loop builder"
	usageKindLoopReviewer = "loop reviewer"
	usageKindArbiter      = "arbiter"
	usageKindDecider      = "decider"
	usageKindJob          = "job"
)

var usageLoopKinds = map[string]string{
	"builder": usageKindLoopBuilder, "reviewer": usageKindLoopReviewer, "brief reviewer": usageKindLoopReviewer,
	"scope reviewer": usageKindLoopReviewer, "arbiter": usageKindArbiter, "decider": usageKindDecider,
}

// usageRunSource finds or makes the source for a loop or job record.
func usageRunSource(ix *usageIndex, key string) *usageSource {
	src := ix.Sources[key]
	if src == nil {
		ix.Next++
		src = &usageSource{ID: ix.Next}
		ix.Sources[key] = src
	}
	return src
}

// replace gives the source a new generation holding rows, when sig says its records changed.
func (src *usageSource) replace(sig string, acc *usageAcc) []usageRow {
	if sig == src.Sig {
		return nil
	}
	src.Sig, src.Gen = sig, src.Gen+1
	return acc.rows(src)
}

func usageSig(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// usageAdvanceLoops reads every loop that may still change.
func usageAdvanceLoops(ix *usageIndex) []usageRow {
	entries, _ := os.ReadDir(loopsDir())
	var added []usageRow
	for _, e := range entries {
		id := e.Name()
		if !e.IsDir() || !loopIDPattern.MatchString(id) {
			continue
		}
		if src := ix.Sources["loop:"+id]; src != nil && src.Final {
			continue
		}
		r, err := loadLoopRun(id)
		if err != nil {
			continue
		}
		src := usageRunSource(ix, "loop:"+id)
		usages := loopUsages(id)
		acc := &usageAcc{}
		for _, u := range usages {
			if u.At.IsZero() || usageLoopKinds[u.Role] == "" {
				continue
			}
			name, rest, _ := strings.Cut(u.Engine, ":")
			model, _, _ := strings.Cut(rest, ":")
			day, offset := usageDayOf(u.At)
			// loopTokens.In is input and cache writes together; the records do not keep them apart.
			// Its CostUSD is 0 when the engine reported none, so only a cost above zero is a report.
			key := usageKey{Day: day, Offset: offset, Engine: name, Model: model, Folder: r.Repo, Kind: usageLoopKinds[u.Role], Loop: id}
			tok := usageTokens{Input: int64(u.Tokens.In), CacheRead: int64(u.Tokens.Cached), Output: int64(u.Tokens.Out)}
			if u.Tokens.CostUSD > 0 {
				acc.addCost(key, tok, u.Tokens.CostUSD)
			} else {
				acc.add(key, tok)
			}
		}
		added = append(added, src.replace(usageSig(usages), acc)...)
		// A finished loop is read for another day before its records are taken as final.
		newest := r.Created
		for _, u := range usages {
			if u.At.After(newest) {
				newest = u.At
			}
		}
		src.Final = !r.live() && time.Since(newest) > 24*time.Hour
	}
	return added
}

// usageAdvanceJobs reads every job run that may still change. A run's tokens are the input and
// output its engine reported; its activity keeps no cache classes.
func usageAdvanceJobs(ix *usageIndex) []usageRow {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	records, _ := filepath.Glob(filepath.Join(home, ".partyline", "jobs", "runs", "*", "*", "run.json"))
	var added []usageRow
	for _, record := range records {
		dir := filepath.Dir(record)
		key := "job:" + filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir))
		if src := ix.Sources[key]; src != nil && src.Final {
			continue
		}
		var run jobs.Run
		var summary jobs.ActivitySummary
		var launch struct {
			Engine   string   `json:"engine"`
			Repo     string   `json:"repo"`
			Worktree string   `json:"worktree"`
			Args     []string `json:"args"`
		}
		if b, err := os.ReadFile(record); err != nil || json.Unmarshal(b, &run) != nil || run.JobID == "" || run.Started.IsZero() {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, "activity-summary.json")); err == nil {
			_ = json.Unmarshal(b, &summary)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "launch.json")); err == nil {
			_ = json.Unmarshal(b, &launch)
		}
		src := usageRunSource(ix, key)
		acc := &usageAcc{}
		if summary.Tokens != nil {
			model := ""
			for i, a := range launch.Args[:max(0, len(launch.Args)-1)] {
				if a == "--model" || a == "-m" {
					model = launch.Args[i+1]
				}
			}
			day, offset := usageDayOf(run.Started)
			acc.add(usageKey{Day: day, Offset: offset, Engine: launch.Engine, Model: model, Folder: launch.Repo, Kind: usageKindJob, Job: run.JobID},
				usageTokens{Input: summary.Tokens.Input, Output: summary.Tokens.Output})
			// Only a run whose tokens are recorded can stand in for its history file.
			if launch.Worktree != "" {
				src.Windows = []usageWindow{{Ref: run.ID, What: "job " + run.JobID + " run " + run.ID, Folder: launch.Worktree, From: run.Started, To: run.Ended}}
			}
		}
		added = append(added, src.replace(usageSig(summary.Tokens), acc)...)
		src.Final = run.State.Terminal()
	}
	return added
}
