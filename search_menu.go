package main

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"time"
)

// Conversation matches for the All sessions screen: typing after `/` there filters the rows by
// title, and also finds the sessions whose conversation holds the words. The screen only reads
// the index; it never brings it up to date (the watcher does, search_watch.go) and never waits
// more than searchMenuWait for an answer.

const (
	searchMenuWait = 150 * time.Millisecond
	searchMenuMin  = 3 // characters typed before the conversations are asked
)

// searchMenuDB is the screen's one connection, opened again when the file is another one
// (`ptln search --reindex`, or a damaged index set aside).
var searchMenuDB struct {
	sync.Mutex
	db   *sql.DB
	file os.FileInfo
}

func searchMenuKey(engine, session string) string { return engine + "\x00" + session }

// searchMenuHits is, for what is typed in the search box, the excerpt of the best match of each
// session whose conversation matches, keyed by searchMenuKey. With no index, or an answer that
// does not come in time, there are none: the title filter still works.
var searchMenuHits = func(typed string) map[string]string {
	searchMenuDB.Lock()
	defer searchMenuDB.Unlock()
	info, err := os.Stat(searchIndexPath())
	if searchMenuDB.db != nil && (err != nil || !os.SameFile(info, searchMenuDB.file)) {
		_ = searchMenuDB.db.Close()
		searchMenuDB.db = nil
	}
	if err != nil {
		return nil
	}
	if searchMenuDB.db == nil {
		db, err := searchOpenRead()
		if err != nil {
			return nil
		}
		searchMenuDB.db, searchMenuDB.file = db, info
	}
	ctx, cancel := context.WithTimeout(context.Background(), searchMenuWait)
	defer cancel()
	// The kept answers only: no git is run for a keystroke. A session whose folders have no
	// current answer is not shown; the next run of the watcher or of `ptln search` asks.
	shown, err := searchShown(searchMenuDB.db)
	var hits []searchHit
	if err == nil {
		hits, err = searchSessions(ctx, searchMenuDB.db, searchQuery{Words: typed, Limit: 50, Prefix: true}, shown)
	}
	if err != nil {
		if ctx.Err() == nil { // not a timeout: the file was replaced or is unreadable
			_ = searchMenuDB.db.Close()
			searchMenuDB.db = nil
		}
		return nil
	}
	out := map[string]string{}
	for _, h := range hits {
		out[searchMenuKey(h.Engine, h.Session)] = h.Excerpt
	}
	return out
}
