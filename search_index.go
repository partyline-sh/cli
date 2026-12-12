package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"modernc.org/sqlite"
)

// The session search index: the text of the conversations the engines saved, in one SQLite file
// with an FTS5 table over it, so `ptln search` and the All sessions screen can answer "where did
// I discuss X". It is a cache: every row was read from an engine's own history, and deleting
// ~/.partyline/search loses nothing but the time to read it again.
//
// What it holds, per message: the session's engine, id and folders, who spoke, when, and the
// text a person or the assistant wrote, redacted (search_redact.go) and then cut to
// searchTextCap. For a tool call it holds the tool's name and one named field of the tools in
// searchTargetFields. No tool output and no file contents are ever read into it.
//
// What it never holds: a conversation that worked in a data boundary (search_member.go).
//
// The design follows the session search of xAI's Grok Build (a rebuildable FTS5 cache with
// recovery); none of its code is here.

const searchSchemaVersion = "2" // 2: every folder a session worked in; cached membership

func searchDir() string       { return filepath.Join(stateDir(), "search") }
func searchIndexPath() string { return filepath.Join(searchDir(), "sessions.sqlite") }

// searchQuarantinePath is where an index that could not be read is moved. One file: the next
// one replaces it. It is removed when a folder joins a boundary, because nothing in it can be
// purged row by row.
func searchQuarantinePath() string { return searchIndexPath() + ".corrupt" }

var searchSchema = []string{
	`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`,
	// One row per session file, or per opencode session. state: 0 indexed, 1 in a boundary (or
	// membership could not be answered), 2 partyline's own work. folder is where it started;
	// folders is every folder it was seen to work in, a JSON list. settled: read to the end of
	// what was there at size and mtime. For opencode size is its message count and mtime its
	// newest change.
	`CREATE TABLE IF NOT EXISTS sources (
		id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE, engine TEXT NOT NULL, home TEXT NOT NULL DEFAULT '',
		session TEXT NOT NULL DEFAULT '', folder TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
		read_to INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0, mtime INTEGER NOT NULL DEFAULT 0,
		dev INTEGER NOT NULL DEFAULT 0, ino INTEGER NOT NULL DEFAULT 0, before_hash TEXT NOT NULL DEFAULT '',
		state INTEGER NOT NULL DEFAULT 0, settled INTEGER NOT NULL DEFAULT 0, folders TEXT NOT NULL DEFAULT '[]')`,
	// The answer to "is this folder in a boundary", with what it rested on (search_member.go).
	`CREATE TABLE IF NOT EXISTS membership (folder TEXT PRIMARY KEY, print TEXT NOT NULL, state INTEGER NOT NULL, asked INTEGER NOT NULL) WITHOUT ROWID`,
	`CREATE TABLE IF NOT EXISTS messages (id INTEGER PRIMARY KEY, source INTEGER NOT NULL, role TEXT NOT NULL, at INTEGER NOT NULL, text TEXT NOT NULL)`,
	`CREATE INDEX IF NOT EXISTS messages_source ON messages(source)`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(text, content='messages', content_rowid='id', tokenize='porter unicode61 remove_diacritics 2')`,
	`CREATE TRIGGER IF NOT EXISTS messages_ai AFTER INSERT ON messages BEGIN
		INSERT INTO messages_fts(rowid, text) VALUES (new.id, new.text); END`,
	`CREATE TRIGGER IF NOT EXISTS messages_ad AFTER DELETE ON messages BEGIN
		INSERT INTO messages_fts(messages_fts, rowid, text) VALUES ('delete', old.id, old.text); END`,
	// A deleted row's terms are taken out of the index, not marked deleted: a purge must leave
	// nothing behind.
	`INSERT INTO messages_fts(messages_fts, rank) VALUES ('secure-delete', 1)`,
	`INSERT OR IGNORE INTO meta VALUES ('schema', '` + searchSchemaVersion + `')`,
}

var errSearchSchema = errors.New("the search index was written by another version")

// searchCorrupt reports whether err says the file is not a usable database.
func searchCorrupt(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() & 0xff {
		case 11, 26: // SQLITE_CORRUPT, SQLITE_NOTADB
			return true
		}
	}
	return err != nil && (strings.Contains(err.Error(), "malformed") || strings.Contains(err.Error(), "not a database"))
}

func searchDSN(path, mode string, pragmas ...string) string {
	q := "mode=" + mode
	for _, p := range pragmas {
		q += "&_pragma=" + p
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: q}).String()
}

// searchOpen opens the index for writing, making it when it is not there. A file that is not a
// usable database is moved to searchQuarantinePath and an empty index takes its place; one of
// another schema version is removed. The caller holds the search lock: only a writer replaces
// the file.
func searchOpen() (*sql.DB, error) {
	path := searchIndexPath()
	db, err := searchOpenFile(path)
	switch {
	case err == nil:
		return db, nil
	case errors.Is(err, errSearchSchema):
		searchRemoveFiles(path)
	case searchCorrupt(err):
		searchSetAside(path)
	default:
		return nil, err
	}
	return searchOpenFile(path)
}

// searchSetAside moves an index that is not a usable database out of the way. While a boundary
// is declared it is removed instead: a copy nothing can purge must not be kept.
func searchSetAside(path string) {
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
	if boundariesDeclared() || os.Rename(path, searchQuarantinePath()) != nil {
		_ = os.Remove(path)
	}
}

func searchRemoveFiles(path string) {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
}

func searchOpenFile(path string) (*sql.DB, error) {
	if err := searchPrivateDir(); err != nil {
		return nil, err
	}
	// Made before SQLite opens it, so the file and the journals SQLite makes beside it are private.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(0o600)
	_ = f.Close()
	db, err := sql.Open("sqlite", searchDSN(path, "rwc", "busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)", "secure_delete(ON)"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) (*sql.DB, error) {
		_ = db.Close()
		return nil, err
	}
	var version string
	switch err := db.QueryRow(`SELECT value FROM meta WHERE key = 'schema'`).Scan(&version); {
	case err == nil && version != searchSchemaVersion:
		return fail(errSearchSchema)
	case err == nil:
		return db, nil
	case searchCorrupt(err):
		return fail(err)
	}
	// No meta table (a new file) or no version row: write the schema.
	for _, stmt := range searchSchema {
		if _, err := db.Exec(stmt); err != nil {
			return fail(fmt.Errorf("search index: %w", err))
		}
	}
	return db, nil
}

// searchPrivateDir makes the index's folder, and closes one that was left open to others.
func searchPrivateDir() error {
	dir := searchDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if info, err := os.Stat(dir); err == nil && info.Mode().Perm() != 0o700 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// searchCheckpointKey marks rows as removed but possibly still in the write-ahead log.
const searchCheckpointKey = "needs_checkpoint"

// searchRemoved notes, in the transaction that removes rows, that the log must be cut.
func searchRemoved(x searchExec) error {
	_, err := x.Exec(`INSERT INTO meta VALUES ('` + searchCheckpointKey + `', '1') ON CONFLICT(key) DO UPDATE SET value = '1'`)
	return err
}

// searchCheckpoint folds the write-ahead log into the file and cuts it to nothing when rows
// were removed since the last time that worked: until then the log holds the pages as they
// were. A reader in the middle of a query makes it fail; the mark stays and the next run tries
// again.
func searchCheckpoint(db *sql.DB) {
	var marked string
	if db.QueryRow(`SELECT value FROM meta WHERE key = '`+searchCheckpointKey+`'`).Scan(&marked) != nil || marked != "1" {
		return
	}
	// The mark is cleared first and put back if the cut fails, so clearing it never leaves a
	// page in the log after the cut.
	_, _ = db.Exec(`UPDATE meta SET value = '0' WHERE key = '` + searchCheckpointKey + `'`)
	// A reader is waited for only a moment: `ptln boundary add` does not stall behind a screen.
	_, _ = db.Exec(`PRAGMA busy_timeout = 200`)
	var busy, logged, moved int
	err := db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logged, &moved)
	_, _ = db.Exec(`PRAGMA busy_timeout = 5000`)
	if err != nil || busy != 0 {
		_, _ = db.Exec(`UPDATE meta SET value = '1' WHERE key = '` + searchCheckpointKey + `'`)
	}
}

// searchOpenRead opens the index for a query. It makes nothing and repairs nothing: with no
// usable index there is an error, and the next writer puts that right.
func searchOpenRead() (*sql.DB, error) {
	path := searchIndexPath()
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", searchDSN(path, "ro", "busy_timeout(300)"))
	if err != nil {
		return nil, err
	}
	var version string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'schema'`).Scan(&version); err != nil || version != searchSchemaVersion {
		_ = db.Close()
		if err == nil {
			err = errSearchSchema
		}
		return nil, err
	}
	return db, nil
}

// searchLocked runs fn holding the index's lock, which every writer takes. With wait false it
// does not queue behind another writer: ran is then false and fn was not called.
func searchLocked(wait bool, fn func() error) (ran bool, err error) {
	if err := searchPrivateDir(); err != nil {
		return false, err
	}
	f, err := os.OpenFile(filepath.Join(searchDir(), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false, err
	}
	defer f.Close()
	_ = f.Chmod(0o600)
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		if !wait && errors.Is(err, syscall.EWOULDBLOCK) {
			return false, nil
		}
		return false, err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return true, fn()
}
