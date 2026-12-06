package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"
)

// opencode keeps every message in one SQLite store, read through sqliteQuery's read-only
// connection (docs/plans/usage-measurements.md). Version 1 writes table message; version 2 keeps
// the same file, writes session_message and session_v2, leaves the old table in place and copies
// its messages into the new one. Both are read, each from its own stored position (the last rowid
// read), and a table that does not exist yields nothing. A cost opencode reports is kept as
// reported cost.
//
// A message that is in both tables is counted once: from the old table if that table had been read
// past it before the new table was first seen, otherwise from the new one.

const opencodeUsageBatch = 5000

// opencodeUsageSettle is how long a message without a completion time is waited for before it is
// counted as it stands: opencode rewrites the row while the answer streams.
const opencodeUsageSettle = time.Hour

var errOpencodeUnfinished = errors.New("a message is still being written")

const opencodeUsageColumns = `
	COALESCE(json_extract(m.data, '$.cost'), -1),
	COALESCE(json_extract(m.data, '$.tokens.input'), 0), COALESCE(json_extract(m.data, '$.tokens.output'), 0),
	COALESCE(json_extract(m.data, '$.tokens.reasoning'), 0),
	COALESCE(json_extract(m.data, '$.tokens.cache.read'), 0), COALESCE(json_extract(m.data, '$.tokens.cache.write'), 0),
	COALESCE(json_extract(m.data, '$.time.created'), m.time_created),
	json_extract(m.data, '$.time.completed') IS NOT NULL, m.time_updated`

// opencodeUsageRead reads the messages after the source's positions. It returns why the store could
// not be read, and the source is then unchanged.
func opencodeUsageRead(path string, src *usageSource, acc *usageAcc, stop func() bool) error {
	saved := *src
	err := opencodeUsageTables(path, src, acc, stop)
	if errors.Is(err, errOpencodeRebuilt) {
		err = opencodeUsageTables(path, src, acc, stop)
	}
	if err != nil {
		*src = saved
		*acc = usageAcc{}
	}
	return err
}

func opencodeUsageTables(path string, src *usageSource, acc *usageAcc, stop func() bool) error {
	tables := map[string]bool{}
	err := sqliteQueryErr(path, `SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('message', 'session_message', 'session_v2')`, func(r *sql.Rows) error {
		var name string
		err := r.Scan(&name)
		tables[name] = true
		return err
	})
	if err != nil {
		return err
	}
	if tables["session_message"] && src.Frozen == nil {
		at := src.Offset // the old table was read this far before the new one was first seen
		src.Frozen = &at
	}
	if tables["message"] {
		// Version 1: the model and the folder are in the message. A message also in the new table is left to it.
		also := ""
		if tables["session_message"] {
			also = ` AND m.id NOT IN (SELECT id FROM session_message)`
		}
		err = opencodeUsageTable(path, src, acc, stop, "message", &src.Offset, `
			SELECT m.rowid, m.session_id, '', COALESCE(json_extract(m.data, '$.path.cwd'), ''),
			  COALESCE(json_extract(m.data, '$.providerID'), ''), COALESCE(json_extract(m.data, '$.modelID'), ''),`+opencodeUsageColumns+`
			FROM message m WHERE m.rowid > %d AND json_extract(m.data, '$.role') = 'assistant'`+also)
	}
	if err == nil && tables["session_message"] {
		// Version 2: the folder and the parent session are the session's. A session with a parent is a subagent's.
		session, join := `'', ''`, ``
		if tables["session_v2"] {
			session, join = `COALESCE(s.parent_id, ''), COALESCE(s.directory, '')`, ` LEFT JOIN session_v2 s ON s.id = m.session_id`
		}
		counted := ""
		if tables["message"] && *src.Frozen > 0 {
			counted = fmt.Sprintf(` AND m.id NOT IN (SELECT id FROM message WHERE rowid <= %d)`, *src.Frozen)
		}
		err = opencodeUsageTable(path, src, acc, stop, "session_message", &src.Offset2, `
			SELECT m.rowid, m.session_id, `+session+`,
			  COALESCE(json_extract(m.data, '$.model.providerID'), ''), COALESCE(json_extract(m.data, '$.model.id'), ''),`+opencodeUsageColumns+`
			FROM session_message m`+join+` WHERE m.rowid > %d AND m.type = 'assistant'`+counted)
	}
	return err
}

// opencodeUsageTable reads one table from *position. query has one %d, the position.
func opencodeUsageTable(path string, src *usageSource, acc *usageAcc, stop func() bool, table string, position *int64, query string) error {
	highest := int64(-1)
	if err := sqliteQueryErr(path, `SELECT COALESCE(MAX(rowid), 0) FROM `+table, func(r *sql.Rows) error { return r.Scan(&highest) }); err != nil {
		return err
	}
	if highest >= 0 && highest < *position {
		// Fewer messages than were read: the store was rebuilt. Read it all again; its old rows are replaced.
		*acc = usageAcc{}
		src.Offset, src.Offset2, src.Frozen, src.Gen = 0, 0, nil, src.Gen+1
		return errOpencodeRebuilt
	}
	for {
		n, last := 0, *position
		err := sqliteQueryErr(path, fmt.Sprintf(query+` ORDER BY m.rowid LIMIT %d`, *position, opencodeUsageBatch), func(r *sql.Rows) error {
			var row struct {
				id                                              int64
				session, parent, folder, provider, model        string
				cost, in, out, reasoning, cacheRead, cacheWrite float64
				created, updated                                float64
				completed                                       bool
			}
			if err := r.Scan(&row.id, &row.session, &row.parent, &row.folder, &row.provider, &row.model, &row.cost, &row.in, &row.out, &row.reasoning,
				&row.cacheRead, &row.cacheWrite, &row.created, &row.completed, &row.updated); err != nil {
				return err
			}
			if !row.completed && time.Since(time.UnixMilli(int64(row.updated))) < opencodeUsageSettle {
				return errOpencodeUnfinished
			}
			n, last = n+1, row.id
			day, offset := usageDayOf(time.UnixMilli(int64(row.created)))
			model := row.model
			if row.provider != "" {
				model = row.provider + "/" + row.model
			}
			key := usageKey{Day: day, Offset: offset, Home: src.Home, Engine: "opencode", Model: model, Folder: row.folder, Session: row.session}
			if row.parent != "" {
				key.Session, key.Kind = row.parent, usageKindSubagent
			}
			tok := usageTokens{Input: int64(row.in), CacheWrite: int64(row.cacheWrite), CacheRead: int64(row.cacheRead), Output: int64(row.out + row.reasoning)}
			if row.cost >= 0 {
				acc.addCost(key, tok, row.cost) // a cost of zero is still what the engine reported
			} else {
				acc.add(key, tok)
			}
			return nil
		})
		*position = last
		if errors.Is(err, errOpencodeUnfinished) {
			return nil
		}
		if err != nil {
			return err
		}
		if n < opencodeUsageBatch || stop() {
			return nil
		}
	}
}

// errOpencodeRebuilt: the source was started over; the caller reads it again.
var errOpencodeRebuilt = errors.New("the store was rebuilt")

// opencodeUsageSource is the store's source under home, or nil when there is no store. A store
// that was replaced is read again from the start and its old rows replaced. fresh says the source
// is not in the index yet: it is added once a read succeeds.
func opencodeUsageSource(ix *usageIndex, home string) (path string, src *usageSource, fresh bool) {
	path = opencodeDB(home)
	info, err := os.Stat(path)
	if err != nil {
		return path, nil, false
	}
	dev, ino := usageFileIdentity(info)
	src = ix.Sources[path]
	if src == nil {
		src, fresh = &usageSource{Gen: 1}, true
	} else if dev != src.Dev || ino != src.Ino {
		*src = usageSource{ID: src.ID, Gen: src.Gen + 1}
	}
	src.Home, src.Engine, src.Dev, src.Ino = home, "opencode", dev, ino
	return path, src, fresh
}
