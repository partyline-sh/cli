package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const usageKindSubagent = "subagent"

// The usage index: what each history file has been read up to, and day rows of tokens. It lives in
// ~/.partyline/usage and holds counts, model ids, folder paths and session ids, never message
// text. Deleting the directory only costs a rebuild. docs/plans/usage.md.

// usageTokens keeps the four classes apart. They are never summed into one figure.
type usageTokens struct {
	Input      int64 `json:"input"`       // input at the full rate
	CacheWrite int64 `json:"cache_write"` // input written to the cache
	CacheRead  int64 `json:"cache_read"`  // input read from the cache
	Output     int64 `json:"output"`      // output, reasoning included
}

func (t *usageTokens) add(o usageTokens) {
	t.Input, t.CacheWrite, t.CacheRead, t.Output = t.Input+o.Input, t.CacheWrite+o.CacheWrite, t.CacheRead+o.CacheRead, t.Output+o.Output
}

func (t usageTokens) neg() usageTokens {
	return usageTokens{-t.Input, -t.CacheWrite, -t.CacheRead, -t.Output}
}

// fresh is what is paid at the full rate plus output (as loop_usage.go's table has it). It orders
// rows; it is not shown as a total.
func (t usageTokens) fresh() int64 { return t.Input + t.CacheWrite + t.Output }

// usageClasses turns an engine's usage object into the four classes through the one conversion in
// internal/tokenuse: cacheWrite is the part of its full-rate input that was a cache write.
func usageClasses(u engineUsage, cacheWrite int) usageTokens {
	return usageTokens(u.Classes(cacheWrite))
}

// usageKey is what a day row is keyed by.
type usageKey struct {
	Day     string `json:"day"`            // local calendar day, 2006-01-02
	Offset  string `json:"utc_offset"`     // the UTC offset that day was cut with, -07:00
	Home    string `json:"home"`           // account home the history was read under
	Engine  string `json:"engine"`         //
	Model   string `json:"model"`          //
	Folder  string `json:"folder"`         //
	Session string `json:"session"`        // a subagent's rows carry its parent session
	Kind    string `json:"kind,omitempty"` // "" is a person's session; else subagent, loop builder, loop reviewer, arbiter, decider, job
	Loop    string `json:"loop,omitempty"` // the loop a loop kind's row belongs to; Folder is its repository
	Job     string `json:"job,omitempty"`  // the job a job row belongs to
	// Unreported: a finished job run whose record holds no tokens (it was written before job runs
	// recorded them). Its row carries none and is kept, so the run is shown as not reported
	// rather than left out.
	Unreported bool `json:"tokens_not_reported,omitempty"`
}

// usageRow is one appended line of the rows file: tokens to add (or, when a request was seen again,
// to take away) under a key, from one pass over one source.
type usageRow struct {
	Source int `json:"f"`
	Gen    int `json:"g"`
	usageKey
	usageTokens
}

// usageSource is one history file or store, or one loop or job record: how far it has been read,
// and what the next read needs to know.
type usageSource struct {
	ID      int    `json:"id"`
	Home    string `json:"home"`
	Engine  string `json:"engine"`
	Gen     int    `json:"gen"` // rows of an older generation were replaced by a re-read
	Offset  int64  `json:"offset"`
	Size    int64  `json:"size"`
	Dev     uint64 `json:"dev"`
	Ino     uint64 `json:"ino"`
	Skipped int    `json:"skipped_lines,omitempty"` // lines over usageLineCap
	ModTime int64  `json:"mtime,omitempty"`         // when it was last written, as read
	Before  string `json:"before,omitempty"`        // a hash of the bytes just before Offset (usage_files.go)
	// Unreadable is why the last read failed. It is tried again on every run.
	Unreadable string `json:"unreadable,omitempty"`

	Session string         `json:"session,omitempty"`
	Folder  string         `json:"folder,omitempty"`
	Model   string         `json:"model,omitempty"`  // codex: the latest turn_context model
	Totals  *codexTotals   `json:"totals,omitempty"` // codex: the last cumulative reading
	Recent  []usageRequest `json:"recent,omitempty"` // claude: the last requests counted
	Seen    int            `json:"seen,omitempty"`   // claude: hashes committed in its set of counted requests

	// opencode: Offset is the last rowid read of table message; these are the same for
	// session_message, and how far message had been read when session_message was first seen.
	Offset2 int64  `json:"offset2,omitempty"`
	Frozen  *int64 `json:"frozen,omitempty"`

	// What ties a history file to a loop or job run (usage_runs.go): the one folder it ran in and
	// the time of its first and last counted line.
	Mixed bool      `json:"mixed,omitempty"` // it ran in more than one folder
	First time.Time `json:"first,omitzero"`
	Last  time.Time `json:"last,omitzero"`
	Tied  string    `json:"tied,omitempty"` // the run it belongs to; its rows are then not counted

	// A loop or job record.
	Sig     string        `json:"sig,omitempty"`     // what its records were when its rows were written
	Final   bool          `json:"final,omitempty"`   // the run ended: its records no longer change
	Windows []usageWindow `json:"windows,omitempty"` // the runs a history file can be tied to

	tail bool // this run read to the end; what is left is a line still being written
}

type usageIndex struct {
	Version  int                     `json:"version"`
	Next     int                     `json:"next"`      // next source id
	RowsFile string                  `json:"rows_file"` // the current rows file
	RowsSize int64                   `json:"rows_size"` // its committed length; bytes past it were never committed
	Sources  map[string]*usageSource `json:"sources"`   // by path
}

const usageIndexVersion = 5 // 5: rows carry no cost; job rows carry their model and cache classes

func usageDir() string { return filepath.Join(stateDir(), "usage") }

// withUsageIndex runs fn on the index under the directory's lock and saves what fn appended.
// rows is every committed row of a current generation.
func withUsageIndex(fn func(ix *usageIndex, rows []usageRow) ([]usageRow, error)) error {
	dir := usageDir()
	return withJobsFileLock(filepath.Join(dir, "lock"), func() error {
		ix := &usageIndex{Version: usageIndexVersion, RowsFile: "rows-0.jsonl", Sources: map[string]*usageSource{}}
		before, err := os.ReadFile(filepath.Join(dir, "index.json"))
		if b := before; err == nil {
			var old usageIndex
			if json.Unmarshal(b, &old) == nil && old.Version == usageIndexVersion && old.Sources != nil && filepath.Base(old.RowsFile) == old.RowsFile {
				ix = &old
			} else {
				// An index of another version, or one that cannot be read, is discarded whole: its
				// rows files and its sets of counted requests go with it, and the history is read again.
				stale, _ := filepath.Glob(filepath.Join(dir, "rows-*.jsonl"))
				for _, path := range stale {
					_ = os.Remove(path)
				}
				_ = os.RemoveAll(filepath.Join(dir, "seen"))
			}
		}
		// The rows file is gone or shorter than what was committed: the index no longer says what
		// was counted. Start over under a new name; the history is read again.
		if info, err := os.Stat(filepath.Join(dir, ix.RowsFile)); (err != nil && ix.RowsSize > 0) || (err == nil && info.Size() < ix.RowsSize) {
			var n int
			_, _ = fmt.Sscanf(ix.RowsFile, "rows-%d.jsonl", &n)
			_ = os.Remove(filepath.Join(dir, ix.RowsFile))
			_ = os.RemoveAll(filepath.Join(dir, "seen"))
			ix = &usageIndex{Version: usageIndexVersion, RowsFile: fmt.Sprintf("rows-%d.jsonl", n+1), Sources: map[string]*usageSource{}}
		}
		rows, lines, err := usageReadRows(filepath.Join(dir, ix.RowsFile), ix)
		if err != nil {
			return err
		}
		added, err := fn(ix, rows)
		if err != nil {
			return err
		}
		if after, _ := json.Marshal(ix); len(added) == 0 && (ix.Next == 0 || bytes.Equal(after, before)) {
			return nil // nothing new: write nothing
		}
		return usageCommit(dir, ix, rows, added, lines)
	})
}

// saw notes where and when a counted line of a history file ran.
func (src *usageSource) saw(folder string, at time.Time) {
	if folder != "" && src.Folder != "" && folder != src.Folder {
		src.Mixed = true
	}
	if folder != "" {
		src.Folder = folder
	}
	if at.IsZero() {
		return
	}
	if src.First.IsZero() || at.Before(src.First) {
		src.First = at
	}
	if at.After(src.Last) {
		src.Last = at
	}
}
