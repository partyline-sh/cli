package main

import (
	"database/sql"
	"fmt"
)

// An opencode conversation is read for the phone from opencode's store, not from a file of the
// session's own, and the pane's process may name a session (--session <id>) that was started in
// another folder. So, as remoteTranscriptOutside does for Claude and Codex, the folder the store
// records for the session itself is asked about, on every read. A folder the store does not
// record, or a store that cannot be read, is withheld while any boundary is declared.

// opencodeSessionDirs lists the folders opencode recorded for session in the store at path, from
// both generations of its tables.
func opencodeSessionDirs(path, session string) ([]string, error) {
	var tables, dirs []string
	scan := func(into *[]string) func(*sql.Rows) error {
		return func(r *sql.Rows) error {
			var s sql.NullString
			if err := r.Scan(&s); err != nil {
				return err
			}
			if s.Valid && s.String != "" {
				*into = append(*into, s.String)
			}
			return nil
		}
	}
	if err := sqliteQueryErr(path, `SELECT name FROM sqlite_master WHERE type = 'table' AND name IN ('session', 'session_v2')`, scan(&tables)); err != nil {
		return nil, err
	}
	for _, table := range tables {
		if err := sqliteQueryErr(path, fmt.Sprintf("SELECT directory FROM %s WHERE id = ?", table), scan(&dirs), session); err != nil {
			return nil, err
		}
	}
	return dirs, nil
}

// remoteOpencodeOutside: the opencode session's conversation may be read for the phone. Asked
// after the access rule, like every other boundary decision on a phone read.
func remoteOpencodeOutside(path, session string) bool {
	dirs, err := opencodeSessionDirs(path, session)
	if err != nil {
		return !boundariesDeclared()
	}
	return remoteBoundaryRefusal("transcript", "opencode:"+session, dirs...) == nil
}
