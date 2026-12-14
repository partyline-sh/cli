package main

import (
	"database/sql"
	"encoding/json"
	"slices"
	"sync/atomic"
)

// A source is one session the index knows: a claude or codex history file, or one opencode
// session of a store. Its row says how far it was read, so the next run reads only what is new.

const (
	searchIndexed  = 0 // its conversation is in the index
	searchBoundary = 1 // its folder is in a data boundary, or that could not be answered
	searchOwn      = 2 // partyline's own work (a loop's builder, a job), which the picker hides too
)

type searchSource struct {
	id                     int64
	path, engine, home     string
	session, folder, title string
	readTo, size, mtime    int64
	dev, ino               uint64
	before                 string
	state                  int
	settled                bool
	folders                []string // every folder it was seen to work in, folder included
	seen                   bool     // found in the engine's store on this run
	changed                bool     // its row needs writing
}

type searchExec interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func searchLoadSources(db *sql.DB) (map[string]*searchSource, error) {
	rows, err := db.Query(`SELECT id, path, engine, home, session, folder, title, read_to, size, mtime, dev, ino, before_hash, state, settled, folders FROM sources`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*searchSource{}
	for rows.Next() {
		s := &searchSource{}
		var dev, ino int64
		var folders string
		if err := rows.Scan(&s.id, &s.path, &s.engine, &s.home, &s.session, &s.folder, &s.title, &s.readTo, &s.size, &s.mtime, &dev, &ino, &s.before, &s.state, &s.settled, &folders); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(folders), &s.folders)
		s.dev, s.ino = uint64(dev), uint64(ino)
		out[s.path] = s
	}
	return out, rows.Err()
}

// save writes the source's row, giving a new source its id.
func (s *searchSource) save(x searchExec) error {
	if s.id == 0 {
		res, err := x.Exec(`INSERT INTO sources (path, engine, home) VALUES (?, ?, ?)`, s.path, s.engine, s.home)
		if err != nil {
			return err
		}
		if s.id, err = res.LastInsertId(); err != nil {
			return err
		}
	}
	folders, _ := json.Marshal(append([]string{}, s.folders...))
	_, err := x.Exec(`UPDATE sources SET session = ?, folder = ?, title = ?, read_to = ?, size = ?, mtime = ?, dev = ?, ino = ?, before_hash = ?, state = ?, settled = ?, folders = ? WHERE id = ?`,
		s.session, s.folder, s.title, s.readTo, s.size, s.mtime, int64(s.dev), int64(s.ino), s.before, s.state, s.settled, string(folders), s.id)
	s.changed = false
	return err
}

// forget removes what was read from the source and starts it over. Its row stays, and so do
// the folders it was seen in: they are why a session in a boundary stays out.
func (s *searchSource) forget(x searchExec) error {
	s.readTo, s.before, s.settled, s.title = 0, "", false, ""
	if s.id == 0 {
		return nil
	}
	return searchDeleteRows(x, s.id)
}

// searchDeleteRows removes a source's rows and marks the log to be cut (searchCheckpoint).
func searchDeleteRows(x searchExec, source int64) error {
	res, err := x.Exec(`DELETE FROM messages WHERE source = ?`, source)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return searchRemoved(x)
	}
	return nil
}

// searchDropSource removes a source whose session is gone from its engine's store.
func searchDropSource(x searchExec, s *searchSource) error {
	if err := searchDeleteRows(x, s.id); err != nil {
		return err
	}
	_, err := x.Exec(`DELETE FROM sources WHERE id = ?`, s.id)
	return err
}

// sawFolder adds a folder the session worked in and reports whether it is new.
func (s *searchSource) sawFolder(dir string) bool {
	if dir == "" || slices.Contains(s.folders, dir) {
		return false
	}
	s.folders = append(s.folders, dir)
	return true
}

// searchCommits counts transactions, so a caller that runs in slices can tell a run that got
// somewhere from one that did not.
var searchCommits atomic.Int64

// searchInTx runs fn in one transaction.
func searchInTx(db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	searchCommits.Add(1)
	return tx.Commit()
}
