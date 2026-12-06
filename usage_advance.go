package main

import "time"

// usageBudget bounds how long one command reads history before it reports what it has.
var usageBudget = 3 * time.Second

// usageLocal is the zone days are cut in.
var usageLocal = func() *time.Location { return time.Local }

// usageDayOf is the local calendar day of t and the UTC offset it was cut with.
func usageDayOf(t time.Time) (day, offset string) {
	t = t.In(usageLocal())
	return t.Format("2006-01-02"), t.Format("-07:00")
}

// usageAcc collects one pass's tokens by key, in first-seen order.
type usageAcc struct {
	at   map[usageKey]int
	keys []usageKey
	toks []usageAmount
}

func (a *usageAcc) add(k usageKey, t usageTokens) { a.addCost(k, t, 0) }

// addCost adds tokens and the cost the engine reported for them.
func (a *usageAcc) addCost(k usageKey, t usageTokens, reported float64) {
	i, ok := a.at[k]
	if !ok {
		if a.at == nil {
			a.at = map[usageKey]int{}
		}
		i = len(a.keys)
		a.at[k] = i
		a.keys, a.toks = append(a.keys, k), append(a.toks, usageAmount{})
	}
	a.toks[i].add(t)
	a.toks[i].Reported += reported
}

func (a *usageAcc) rows(src *usageSource) []usageRow {
	var out []usageRow
	for i, k := range a.keys {
		if a.toks[i] != (usageAmount{}) {
			out = append(out, usageRow{Source: src.ID, Gen: src.Gen, usageKey: k, usageAmount: a.toks[i]})
		}
	}
	return out
}

// usageCoverage is how much of the history the index holds.
type usageCoverage struct {
	State        string `json:"state"` // "complete" or "still indexing"
	Files        int    `json:"files"`
	FilesIndexed int    `json:"files_indexed"`
	Bytes        int64  `json:"bytes"`
	BytesIndexed int64  `json:"bytes_indexed"`
	SkippedLines int    `json:"skipped_lines"` // lines too long to parse, left out
}

// usageAdvance reads what is new in every history file and store, for at most budget, then
// partyline's own loop and job records, and returns the rows to append. notes says, by engine, why
// a store could not be read.
func usageAdvance(ix *usageIndex, budget time.Duration) (added []usageRow, cov usageCoverage, notes map[string]string) {
	deadline := time.Now().Add(budget)
	stop := func() bool { return time.Now().After(deadline) }
	cov, notes = usageCoverage{State: "complete"}, map[string]string{}
	for _, f := range usageHistoryFiles() {
		src := ix.Sources[f.path]
		dev, ino := usageFileIdentity(f.info)
		if src == nil {
			ix.Next++
			src = &usageSource{ID: ix.Next, Gen: 1}
			ix.Sources[f.path] = src
		} else if f.info.Size() < src.Offset || dev != src.Dev || ino != src.Ino {
			// It shrank or is another file: read it again, and its old rows are replaced.
			*src = usageSource{ID: src.ID, Gen: src.Gen + 1}
		}
		src.Home, src.Engine, src.Dev, src.Ino, src.Size = f.home, f.engine, dev, ino, f.info.Size()
		if src.Offset < src.Size && !stop() {
			added = append(added, usageReadSource(f.path, src, stop)...)
		}
		cov.Files++
		cov.Bytes += src.Size
		cov.BytesIndexed += src.Offset
		cov.SkippedLines += src.Skipped
		// A file whose last line is still being written counts as indexed: there is nothing more to read yet.
		if src.Offset >= src.Size || src.tail {
			cov.FilesIndexed++
		} else {
			cov.State = "still indexing"
		}
	}
	found := false
	for _, root := range loadSessionRoots() {
		path, src, fresh := opencodeUsageSource(ix, root.Home)
		if src == nil {
			continue
		}
		found = true
		acc := &usageAcc{}
		if err := opencodeUsageRead(path, src, acc, stop); err != nil {
			notes["opencode"] = err.Error()
			continue
		}
		if fresh {
			ix.Next++
			src.ID = ix.Next
			ix.Sources[path] = src
		}
		added = append(added, acc.rows(src)...)
	}
	if !found {
		notes["opencode"] = "no store found"
	}
	added = append(added, usageAdvanceLoops(ix)...)
	added = append(added, usageAdvanceJobs(ix)...)
	usageTie(ix, time.Now())
	return added, cov, notes
}
