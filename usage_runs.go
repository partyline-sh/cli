package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"time"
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
			acc.add(usageKey{Day: day, Offset: offset, Engine: name, Model: model, Folder: r.Repo, Kind: usageLoopKinds[u.Role], Loop: id},
				usageTokens{Input: int64(u.Tokens.In), CacheRead: int64(u.Tokens.Cached), Output: int64(u.Tokens.Out)})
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
