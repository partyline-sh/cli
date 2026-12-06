package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// The rows file of the usage index: appended to, never edited. index.json holds its committed
// length, so a row is in the index only once the offsets that go with it are saved too.

// usageReadRows reads the committed part of the rows file, keeping the current generations.
func usageReadRows(path string, ix *usageIndex) (rows []usageRow, lines int, err error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, 0, nil
	} else if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, ix.RowsSize))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		lines++
		var r usageRow
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			rows = append(rows, r)
		}
	}
	return usageCurrent(ix, rows), lines, sc.Err()
}

// usageCurrent keeps the rows of each source's current generation: a file read again from the
// start has a new one, and the rows of its earlier reads no longer count.
func usageCurrent(ix *usageIndex, rows []usageRow) []usageRow {
	gen := map[int]int{}
	for _, s := range ix.Sources {
		gen[s.ID] = s.Gen
	}
	out := rows[:0:0]
	for _, r := range rows {
		if r.Gen > 0 && gen[r.Source] == r.Gen {
			out = append(out, r)
		}
	}
	return out
}

// usageRowsSlack is how many lines beyond four per key the rows file may hold before it is merged.
var usageRowsSlack = 2000

// usageCommit appends the new rows, then records the new length and offsets in index.json. A crash
// between the two leaves rows past the committed length, which the next append overwrites. When
// the file holds far more lines than keys it is rewritten merged, under a new name.
func usageCommit(dir string, ix *usageIndex, rows, added []usageRow, lines int) error {
	merged := usageMerge(usageCurrent(ix, append(rows, added...)))
	if lines+len(added) > 4*len(merged)+usageRowsSlack {
		var next int
		_, _ = fmt.Sscanf(ix.RowsFile, "rows-%d.jsonl", &next)
		old := ix.RowsFile
		ix.RowsFile = fmt.Sprintf("rows-%d.jsonl", next+1)
		data := usageEncodeRows(merged)
		if err := writeJobsAtomic(filepath.Join(dir, ix.RowsFile), data); err != nil {
			return err
		}
		ix.RowsSize = int64(len(data))
		if err := usageWriteIndex(dir, ix); err != nil {
			return err
		}
		_ = os.Remove(filepath.Join(dir, old))
		return nil
	}
	if len(added) > 0 {
		f, err := os.OpenFile(filepath.Join(dir, ix.RowsFile), os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		data := usageEncodeRows(added)
		_, err = f.WriteAt(data, ix.RowsSize)
		if err == nil {
			err = f.Truncate(ix.RowsSize + int64(len(data)))
		}
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		ix.RowsSize += int64(len(data))
	}
	return usageWriteIndex(dir, ix)
}

func usageWriteIndex(dir string, ix *usageIndex) error {
	b, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	return writeJobsAtomic(filepath.Join(dir, "index.json"), b)
}

func usageEncodeRows(rows []usageRow) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, r := range rows {
		_ = enc.Encode(r)
	}
	return b.Bytes()
}

// usageMerge sums rows that share a source, generation and key, in first-seen order.
func usageMerge(rows []usageRow) []usageRow {
	type k struct {
		source, gen int
		key         usageKey
	}
	at := map[k]int{}
	var out []usageRow
	for _, r := range rows {
		id := k{r.Source, r.Gen, r.usageKey}
		i, ok := at[id]
		if !ok {
			at[id] = len(out)
			out = append(out, r)
			continue
		}
		out[i].usageTokens.add(r.usageTokens)
		out[i].Reported += r.Reported
	}
	return out
}
