package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// `ptln search <words>`: where a subject was discussed, across every engine's saved
// conversations. It reads the index in ~/.partyline/search (search_index.go), after reading
// what is new in the histories for at most searchBudget. Nothing is sent anywhere.

const searchUsage = "usage: ptln search <words> [--engine claude|codex|opencode] [--project <path>] [--since <when>] [--until <when>] [--limit <n>] [--json]\n       ptln search --reindex"

type searchMode struct{ json, reindex bool }

// searchReport is what `ptln search --json` prints.
type searchReport struct {
	Query   string         `json:"query"`
	Results []searchHit    `json:"results"`
	Index   searchCoverage `json:"index"`
}

var searchNow = time.Now

// searchSlice is how long `ptln search --reindex` holds the index's lock at a time.
const searchSlice = 2 * time.Second

// searchSliceFor is searchSlice; a variable so a test can make a slice run out of time.
var searchSliceFor = func() time.Duration { return searchSlice }

// searchBetweenSlices runs between two slices, with the lock free. It lets a writer that is
// waiting (the purge of `ptln boundary add`) go first.
var searchBetweenSlices = func() { time.Sleep(50 * time.Millisecond) }

func searchMain(args []string) {
	q, mode, err := searchArgs(args)
	if err != nil {
		fatal(err)
	}
	rep, err := searchBuild(q, mode)
	if err != nil {
		fatal(err)
	}
	if mode.json {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return
	}
	searchPrint(os.Stdout, rep, colorOK())
}

func searchArgs(args []string) (q searchQuery, mode searchMode, err error) {
	q.Limit = 10
	var words []string
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch {
		case args[i] == "--":
			words = append(words, args[i+1:]...)
			i = len(args)
			continue
		case name == "--json":
			mode.json = true
			continue
		case name == "--reindex":
			mode.reindex = true
			continue
		case !slices.Contains([]string{"--engine", "--project", "--since", "--until", "--limit"}, name):
			if strings.HasPrefix(args[i], "--") {
				return q, mode, fmt.Errorf("unknown argument %q\n%s", args[i], searchUsage)
			}
			words = append(words, args[i])
			continue
		}
		if !joined {
			if i+1 >= len(args) {
				return q, mode, fmt.Errorf("%s needs a value\n%s", name, searchUsage)
			}
			i++
			value = args[i]
		}
		switch name {
		case "--engine":
			if !slices.Contains(searchEngines, value) {
				return q, mode, fmt.Errorf("--engine %s: the engines whose conversations are indexed are %s (not indexed: %s)\n%s", value, strings.Join(searchEngines, ", "), strings.Join(searchNotIndexed, ", "), searchUsage)
			}
			q.Engine = value
		case "--project":
			if q.Project, err = filepath.Abs(value); err != nil {
				return q, mode, fmt.Errorf("--project %s: %v", value, err)
			}
		case "--since":
			if q.Since, err = searchWhen(value, false); err != nil {
				return q, mode, fmt.Errorf("--since %v\n%s", err, searchUsage)
			}
		case "--until":
			if q.Until, err = searchWhen(value, true); err != nil {
				return q, mode, fmt.Errorf("--until %v\n%s", err, searchUsage)
			}
		case "--limit":
			if q.Limit, err = strconv.Atoi(value); err != nil || q.Limit < 1 || q.Limit > 200 {
				return q, mode, fmt.Errorf("--limit %s: a number of sessions from 1 to 200\n%s", value, searchUsage)
			}
		}
	}
	q.Words = strings.Join(words, " ")
	if _, err := searchMatchExpr(q.Words, false); err != nil && !(mode.reindex && len(words) == 0) {
		return q, mode, fmt.Errorf("%v\n%s", err, searchUsage)
	}
	return q, mode, nil
}

// searchWhen reads a point in time: 7d or 12h before now, a local day (2026-03-01), or an
// RFC 3339 time. As an end, a day means through the end of that day.
func searchWhen(value string, end bool) (time.Time, error) {
	if n, err := strconv.Atoi(strings.TrimRight(value, "dh")); err == nil && n >= 0 && len(value) > 1 {
		switch value[len(value)-1] {
		case 'd':
			return searchNow().AddDate(0, 0, -n), nil
		case 'h':
			return searchNow().Add(-time.Duration(n) * time.Hour), nil
		}
	}
	if t, err := time.ParseInLocation("2006-01-02", value, time.Local); err == nil {
		if end {
			t = t.AddDate(0, 0, 1)
		}
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%s: give 7d, 12h, a day as 2026-03-01, or an RFC 3339 time", value)
}

// searchBuild brings the index up to date within the budget and answers q from it. With
// --reindex the index is removed first and read again to the end.
func searchBuild(q searchQuery, mode searchMode) (searchReport, error) {
	rep := searchReport{Query: q.Words, Results: []searchHit{}}
	var cov searchCoverage
	var ran bool
	var err error
	if mode.reindex {
		if _, err := searchLocked(true, func() error {
			searchRemoveFiles(searchIndexPath())
			_ = os.Remove(searchQuarantinePath())
			return nil
		}); err != nil {
			return rep, err
		}
		// In slices, with the lock given up between them: `ptln boundary add` purges at once
		// and the next slice asks membership again, not after the whole history was read.
		for {
			slice, before := searchSliceFor(), searchCommits.Load()
			cov, ran, err = searchRun(slice, true)
			if err != nil || (cov.Pending == 0 && cov.Unchecked == 0) || (slice > 0 && searchCommits.Load() == before) {
				break
			}
			searchBetweenSlices()
		}
	} else {
		cov, ran, err = searchRun(searchBudget, false)
	}
	if err != nil {
		return rep, fmt.Errorf("the search index could not be brought up to date: %w", err)
	}
	rep.Index = cov
	db, err := searchOpenRead()
	if err != nil {
		if ran {
			return rep, fmt.Errorf("the search index could not be read: %w", err)
		}
		// Another process is writing it for the first time, or repairing it.
		rep.Index = searchCoverage{State: "still indexing", Engines: searchEngines, NotIndexed: searchNotIndexed}
		return rep, nil
	}
	defer db.Close()
	if !ran {
		// The watcher is in the middle of a run: answer from what it has committed.
		if saved, ok := searchLoadCoverage(db); ok {
			rep.Index = saved
		} else {
			rep.Index = searchCoverage{State: "still indexing", Engines: searchEngines, NotIndexed: searchNotIndexed}
		}
	}
	if q.Words == "" {
		return rep, nil
	}
	shown, err := searchShown(db)
	if err != nil {
		return rep, err
	}
	hits, err := searchSessions(context.Background(), db, q, shown)
	if err != nil {
		return rep, err
	}
	rep.Results = hits
	return rep, nil
}
