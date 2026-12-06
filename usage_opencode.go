package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"
)

// opencode keeps every message in one SQLite store. An assistant row's data has providerID,
// modelID, cost, tokens {input, output, reasoning, cache {read, write}}, path.cwd and time
// (docs/plans/usage-measurements.md). The store is read through sqliteQuery's read-only
// connection, and the position kept is the last message rowid read. A cost it reports is kept as
// reported cost. Its subagent sessions are not told apart from the person's: every row is a session's.

const opencodeUsageBatch = 5000

// opencodeUsageSettle is how long a message without a completion time is waited for before it is
// counted as it stands: opencode rewrites the row while the answer streams.
const opencodeUsageSettle = time.Hour

var errOpencodeUnfinished = errors.New("a message is still being written")

// opencodeUsageRead reads the messages after the source's position. It returns why the store could
// not be read, and the source is then unchanged.
func opencodeUsageRead(path string, src *usageSource, acc *usageAcc, stop func() bool) error {
	saved := *src
	highest := int64(-1)
	if err := sqliteQueryErr(path, `SELECT COALESCE(MAX(rowid), 0) FROM message`, func(r *sql.Rows) error { return r.Scan(&highest) }); err != nil {
		return err
	}
	if highest >= 0 && highest < src.Offset {
		// Fewer messages than were read: the store was rebuilt. Read it again; its old rows are replaced.
		src.Offset, src.Gen = 0, src.Gen+1
	}
	for {
		n, last := 0, src.Offset
		err := sqliteQueryErr(path, fmt.Sprintf(`
			SELECT m.rowid, m.session_id,
			  COALESCE(json_extract(m.data, '$.providerID'), ''), COALESCE(json_extract(m.data, '$.modelID'), ''),
			  COALESCE(json_extract(m.data, '$.cost'), 0),
			  COALESCE(json_extract(m.data, '$.tokens.input'), 0), COALESCE(json_extract(m.data, '$.tokens.output'), 0),
			  COALESCE(json_extract(m.data, '$.tokens.reasoning'), 0),
			  COALESCE(json_extract(m.data, '$.tokens.cache.read'), 0), COALESCE(json_extract(m.data, '$.tokens.cache.write'), 0),
			  COALESCE(json_extract(m.data, '$.path.cwd'), ''),
			  COALESCE(json_extract(m.data, '$.time.created'), m.time_created),
			  json_extract(m.data, '$.time.completed') IS NOT NULL, m.time_updated
			FROM message m
			WHERE m.rowid > %d AND json_extract(m.data, '$.role') = 'assistant'
			ORDER BY m.rowid LIMIT %d`, src.Offset, opencodeUsageBatch), func(r *sql.Rows) error {
			var row struct {
				id                                              int64
				session, provider, model, cwd                   string
				cost, in, out, reasoning, cacheRead, cacheWrite float64
				created, updated                                float64
				completed                                       bool
			}
			if err := r.Scan(&row.id, &row.session, &row.provider, &row.model, &row.cost, &row.in, &row.out, &row.reasoning,
				&row.cacheRead, &row.cacheWrite, &row.cwd, &row.created, &row.completed, &row.updated); err != nil {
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
			acc.addCost(usageKey{Day: day, Offset: offset, Home: src.Home, Engine: "opencode", Model: model, Folder: row.cwd, Session: row.session},
				usageTokens{Input: int64(row.in), CacheWrite: int64(row.cacheWrite), CacheRead: int64(row.cacheRead), Output: int64(row.out + row.reasoning)}, row.cost)
			return nil
		})
		src.Offset = last
		if errors.Is(err, errOpencodeUnfinished) {
			return nil
		}
		if err != nil {
			*src = saved
			*acc = usageAcc{}
			return err
		}
		if n < opencodeUsageBatch || stop() {
			return nil
		}
	}
}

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
