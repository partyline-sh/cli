package main

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"sort"
	"strings"
	"time"
)

// Reading opencode's store into the index. opencode rewrites a message's row while its answer
// streams and can remove rows (undo), so a session is not read by position: it is read again,
// whole, whenever its newest change or its number of messages differs from what was indexed.
// The rows and what they say come from the reader the phone's transcript uses
// (opencodeRows, opencodeEntries), which leaves tool output in the store.

type searchOpencodeSession struct {
	id, folder, title string
	stamp, count      int64
}

func searchOpencodeKey(db, session string) string { return db + "#" + session }

// searchOpencodeSessions lists the store's top-level sessions that are not archived, with each
// one's newest change and message count, newest first.
func searchOpencodeSessions(path string) ([]searchOpencodeSession, error) {
	gens, err := opencodeGens(path)
	if err != nil {
		return nil, err
	}
	by := map[string]*searchOpencodeSession{}
	var order []string
	tables := map[int][2]string{1: {"session", "message"}, 2: {"session_v2", "session_message"}}
	for _, g := range gens {
		t := tables[g.n]
		// A store can have a generation's message table and not its session table.
		_ = sqliteQueryErr(path, fmt.Sprintf(`SELECT s.id, COALESCE(s.directory, ''), COALESCE(s.title, ''), COALESCE(s.time_updated, 0)
			FROM %s s WHERE s.parent_id IS NULL AND s.time_archived IS NULL`, t[0]), func(r *sql.Rows) error {
			var s searchOpencodeSession
			if err := r.Scan(&s.id, &s.folder, &s.title, &s.stamp); err != nil {
				return err
			}
			if have := by[s.id]; have != nil {
				have.stamp = max64(have.stamp, s.stamp)
			} else if opencodeID.MatchString(s.id) {
				by[s.id] = &s
				order = append(order, s.id)
			}
			return nil
		})
		err := sqliteQueryErr(path, fmt.Sprintf(`SELECT m.session_id, COUNT(*), COALESCE(MAX(m.time_updated), 0) FROM %s m GROUP BY m.session_id`, t[1]), func(r *sql.Rows) error {
			var id string
			var count, stamp int64
			if err := r.Scan(&id, &count, &stamp); err != nil {
				return err
			}
			if s := by[id]; s != nil {
				s.count, s.stamp = s.count+count, max64(s.stamp, stamp)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	out := make([]searchOpencodeSession, 0, len(order))
	for _, id := range order {
		out = append(out, *by[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].stamp > out[j].stamp })
	return out, nil
}

// searchAdvanceOpencode brings the sessions of one home's opencode store up to date. listed is
// false when the store could not be listed, and its sources are then left as they are.
func searchAdvanceOpencode(db *sql.DB, home string, sources map[string]*searchSource, mem *searchMembership, stop func() bool) (pending int, listed bool, err error) {
	path := opencodeDB(home)
	if _, statErr := os.Stat(path); statErr != nil {
		return 0, errors.Is(statErr, os.ErrNotExist), nil
	}
	sessions, listErr := searchOpencodeSessions(path)
	if listErr != nil {
		return 0, false, listErr
	}
	var gens []ocGen
	for _, s := range sessions {
		key := searchOpencodeKey(path, s.id)
		src := sources[key]
		if src == nil {
			src = &searchSource{path: key, engine: "opencode", home: home, changed: true}
			sources[key] = src
		}
		src.seen = true
		if src.folder != s.folder {
			src.folders = nil // opencode keeps one directory for a session
		}
		src.folder = s.folder
		src.sawFolder(s.folder)
		state := mem.of(src)
		if state == searchUnknown {
			pending++
			continue
		}
		if !src.changed && src.settled && src.state == state && src.size == s.count && src.mtime == s.stamp {
			continue
		}
		if searchOpencodeBusy(src, state, s, time.Now()) {
			continue // read again once it is quiet
		}
		var rows []searchRow
		title := ""
		if state == searchIndexed {
			if stop() {
				pending++
				continue
			}
			if gens == nil {
				if gens, err = opencodeGens(path); err != nil {
					return pending, true, nil
				}
			}
			var readErr error
			// Between its reads the session's read rests as the run does (searchPacer): a long
			// session is the largest single piece of work a run has.
			if rows, title, readErr = searchOpencodeRows(path, s, gens, func() { _ = stop() }); readErr != nil {
				pending++ // locked, or changed while it was read: the next run reads it again
				continue
			}
		}
		err := searchInTx(db, func(tx *sql.Tx) error {
			// A session read before, and still indexed, keeps the rows it still has: a long
			// session that grew by one answer writes that answer, not every row again.
			keep := src.id != 0 && src.state == searchIndexed && state == searchIndexed
			if keep {
				src.readTo, src.before, src.settled, src.title = 0, "", false, ""
			} else if err := src.forget(tx); err != nil {
				return err
			}
			src.session, src.folder, src.title, src.state = s.id, s.folder, title, state
			src.size, src.mtime, src.settled = s.count, s.stamp, true
			if err := src.save(tx); err != nil {
				return err
			}
			if keep {
				return searchReplaceRows(tx, src.id, rows, time.UnixMilli(s.stamp))
			}
			return searchInsert(tx, src.id, rows, time.UnixMilli(s.stamp))
		})
		if err != nil {
			return pending, true, err
		}
	}
	return pending, true, nil
}

// A session opencode is writing now is read again whole on every change, and while an answer
// streams that is every run: a long session's every message re-read, redacted and re-indexed
// each time. One that was indexed before waits until it has been quiet for searchOpencodeQuiet,
// or until what the index holds is searchOpencodeLag behind; meanwhile the index answers from
// the version it read last. A session in a boundary, or one never read, is not held back.
const (
	searchOpencodeQuiet = time.Minute
	searchOpencodeLag   = 10 * time.Minute
)

func searchOpencodeBusy(src *searchSource, state int, s searchOpencodeSession, now time.Time) bool {
	if src.id == 0 || src.changed || !src.settled || src.state != state || state != searchIndexed {
		return false
	}
	last := time.UnixMilli(s.stamp)
	return now.Sub(last) < searchOpencodeQuiet && last.Sub(time.UnixMilli(src.mtime)) < searchOpencodeLag
}

// searchOpencodeRows reads one session's conversation, oldest first, and its title: the one
// opencode gave it, or the first thing the person typed when opencode never named it.
// pause is called between its reads.
func searchOpencodeRows(path string, s searchOpencodeSession, gens []ocGen, pause func()) (rows []searchRow, title string, err error) {
	all, _, err := opencodeRows(path, s.id, gens, nil, true)
	if err != nil {
		return nil, "", err
	}
	var shown []ocRow
	for _, r := range all {
		if r.shown {
			shown = append(shown, r)
		}
	}
	entries := map[string]transcriptEntry{}
	for rest := shown; len(rest) > 0; {
		pause()
		n := min(len(rest), 300)
		some, err := opencodeEntries(path, s.id, gens, rest[:n])
		if err != nil {
			return nil, "", err
		}
		maps.Copy(entries, some)
		rest = rest[n:]
	}
	title = s.title
	unnamed := strings.HasPrefix(title, "New session - ") || strings.TrimSpace(title) == ""
	for _, r := range shown {
		e, ok := entries[r.id]
		if !ok {
			continue
		}
		if unnamed && e.Role == "user" && strings.TrimSpace(e.Text) != "" {
			title, unnamed = e.Text, false
		}
		pause()
		for _, row := range searchRows("opencode", e) {
			row.at = r.stamp
			rows = append(rows, row)
		}
	}
	if unnamed {
		title = ""
	}
	return rows, searchTitle(cleanTitle(title)), nil
}
