package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"time"
)

// One run of the index: membership first, then what is new in the engines' histories, for at
// most a budget. A run that is out of time leaves the rest for the next one.

// searchBudget bounds how long `ptln search` reads history before it answers from what it has.
var searchBudget = 3 * time.Second

// searchEngines are the engines whose conversations partyline can read.
var searchEngines = []string{"claude", "codex", "opencode"}

// searchNotIndexed are the engines the session list shows whose conversations are not read.
var searchNotIndexed = []string{"gemini", "antigravity", "goose", "llm"}

// searchCoverage is how much of the saved conversations the index holds.
type searchCoverage struct {
	State    string `json:"state"` // "complete" or "still indexing"
	Sessions int    `json:"sessions"`
	Indexed  int    `json:"sessions_indexed"`
	Pending  int    `json:"sessions_pending"`
	// BackTo is set while sessions are pending: every session written after it is indexed.
	BackTo     *time.Time `json:"indexed_back_to,omitempty"`
	InBoundary int        `json:"sessions_in_a_boundary"` // never indexed
	// Unchecked is how many folders' boundary membership the run had no time to ask about; their
	// sessions are not shown until it is.
	Unchecked  int      `json:"folders_unchecked,omitempty"`
	Engines    []string `json:"engines_indexed"`
	NotIndexed []string `json:"engines_not_indexed"`
	// Notes says, by engine, why a store could not be read.
	Notes map[string]string `json:"notes,omitempty"`
}

// searchAdvance runs once. The caller holds the search lock.
func searchAdvance(db *sql.DB, budget time.Duration) (searchCoverage, error) {
	return searchAdvancePaced(db, budget, nil)
}

// searchAdvancePaced is searchAdvance that calls pace between pieces of work, so a background run
// can rest (searchPacer).
func searchAdvancePaced(db *sql.DB, budget time.Duration, pace func()) (searchCoverage, error) {
	deadline := time.Now().Add(budget)
	stop := func() bool {
		if pace != nil {
			pace()
		}
		return time.Now().After(deadline)
	}
	cov := searchCoverage{State: "complete", Engines: searchEngines, NotIndexed: searchNotIndexed}
	sources, err := searchLoadSources(db)
	if err != nil {
		return cov, err
	}
	mem, err := newSearchMembership(db, stop)
	if err != nil {
		return cov, err
	}
	// Before anything is read: a session now inside a boundary loses its rows. An answer that
	// is not kept costs git, so this too stops at the budget; what it did not reach is unknown,
	// is not shown by a query, and is asked about on the next run.
	if _, err := searchApplyMembership(db, sources, mem); err != nil {
		return cov, err
	}
	var newestPending time.Time
	for _, f := range searchFiles() {
		src, restart := searchSourceForFile(sources, f)
		settled := !restart && !src.changed && src.settled && src.size == f.info.Size() && src.mtime == f.info.ModTime().UnixNano()
		if !settled && !stop() {
			if settled, err = searchAdvanceFile(db, f, src, restart, mem, stop); err != nil {
				return cov, err
			}
		}
		switch {
		case settled && src.id == 0:
			delete(sources, f.path) // not a session yet
		case !settled && (src.id == 0 || src.state == searchIndexed):
			cov.Pending++
			if newestPending.IsZero() {
				newestPending = f.info.ModTime() // files come newest first
			}
		}
	}
	unlisted := map[string]bool{}
	for _, root := range loadSessionRoots() {
		pending, listed, err := searchAdvanceOpencode(db, root.Home, sources, mem, stop)
		if err != nil && searchCorrupt(err) {
			return cov, err
		}
		if err != nil {
			cov.Notes = map[string]string{"opencode": err.Error()}
		}
		if !listed {
			unlisted[root.Home] = true
		}
		cov.Pending += pending
	}
	// A session gone from its engine's store leaves the index too.
	for path, s := range sources {
		gone := !s.seen && s.id != 0
		if gone && s.engine == "opencode" {
			gone = !unlisted[s.home]
		} else if gone {
			_, err := os.Lstat(s.path)
			gone = errors.Is(err, os.ErrNotExist)
		}
		if gone {
			if err := searchInTx(db, func(tx *sql.Tx) error { return searchDropSource(tx, s) }); err != nil {
				return cov, err
			}
			delete(sources, path)
		}
	}
	for _, s := range sources {
		switch {
		case s.id != 0 && s.state == searchOwn:
		case s.id != 0 && s.state == searchBoundary:
			cov.InBoundary++
		default:
			cov.Sessions++ // one not yet looked at counts as pending
		}
	}
	if err := mem.save(db); err != nil {
		return cov, err
	}
	searchCheckpoint(db)
	cov.Indexed = max(cov.Sessions-cov.Pending, 0)
	if cov.Unchecked = mem.unknown; cov.Unchecked > 0 {
		cov.State = "still indexing"
	}
	if cov.Pending > 0 {
		cov.State = "still indexing"
		if !newestPending.IsZero() {
			cov.BackTo = &newestPending
		}
	}
	return cov, searchSaveCoverage(db, cov)
}

// searchSaveCoverage keeps the last run's coverage for a query that could not run one itself.
// It writes only when the coverage changed, so an idle run writes nothing.
func searchSaveCoverage(db *sql.DB, cov searchCoverage) error {
	b, _ := json.Marshal(cov)
	var have string
	if db.QueryRow(`SELECT value FROM meta WHERE key = 'coverage'`).Scan(&have) == nil && have == string(b) {
		return nil
	}
	_, err := db.Exec(`INSERT INTO meta VALUES ('coverage', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(b))
	return err
}

func searchLoadCoverage(db *sql.DB) (cov searchCoverage, ok bool) {
	var have string
	if db.QueryRow(`SELECT value FROM meta WHERE key = 'coverage'`).Scan(&have) != nil {
		return cov, false
	}
	return cov, json.Unmarshal([]byte(have), &cov) == nil
}

// searchRun is one run under the lock: open (repairing a broken index), advance, close. ran is
// false when another process holds the lock and wait is false. An index that turns out to be
// broken part way is set aside, and the next run starts an empty one.
func searchRun(budget time.Duration, wait bool) (cov searchCoverage, ran bool, err error) {
	return searchRunPaced(budget, wait, nil)
}

// searchRunPaced is searchRun with a pace (searchAdvancePaced).
func searchRunPaced(budget time.Duration, wait bool, pace func()) (cov searchCoverage, ran bool, err error) {
	ran, err = searchLocked(wait, func() error {
		if boundariesDeclared() {
			_ = os.Remove(searchQuarantinePath()) // nothing in it can be purged row by row
		}
		db, err := searchOpen()
		if err != nil {
			return err
		}
		cov, err = searchAdvancePaced(db, budget, pace)
		_ = db.Close()
		if searchCorrupt(err) {
			searchSetAside(searchIndexPath())
		}
		return err
	})
	return cov, ran, err
}

// searchCoverageLine is the coverage in a sentence, "" when there is nothing to say.
func searchCoverageLine(cov searchCoverage) string {
	var parts []string
	if cov.Pending > 0 {
		line := "still indexing: "
		if cov.BackTo != nil {
			line += "indexed back to " + cov.BackTo.Local().Format("2006-01-02") + "; "
		}
		parts = append(parts, line+plural(cov.Pending, "1 session", itoa(cov.Pending)+" sessions")+" pending")
	}
	if cov.Unchecked > 0 {
		parts = append(parts, plural(cov.Unchecked, "1 folder", itoa(cov.Unchecked)+" folders")+" still to check against the data boundaries (their sessions are not shown until then)")
	}
	if cov.InBoundary > 0 {
		parts = append(parts, plural(cov.InBoundary, "1 session", itoa(cov.InBoundary)+" sessions")+" in a data boundary not indexed")
	}
	var notes []string
	for engine, why := range cov.Notes {
		notes = append(notes, engine+" could not be read ("+why+")")
	}
	sort.Strings(notes)
	return strings.Join(append(parts, notes...), " · ")
}
