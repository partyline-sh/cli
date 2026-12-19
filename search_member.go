package main

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Boundaries and the search index. The index would be a second copy of every conversation, in
// a file any session on the machine can open, so a conversation that touched a data boundary is
// never kept in it.
//
// A session is inside a boundary, for search, when ANY folder it was seen to work in is: the
// folder its engine recorded at the start, every `cwd` on a claude line, every working folder
// a codex session or turn names, opencode's directory for the session. The folders are
// collected while the session is read and kept with it (sources.folders), so the question can
// be asked again without reading the file again.
//
// A folder is inside a boundary when:
//
//   - boundaryFor, the answer a launch gets, says so, or cannot say (an unreadable boundaries
//     file, a marker with no policy, git that cannot be asked);
//   - it no longer exists, and partyline's record of worktrees (worktree-index.json) ties it,
//     or a folder above it, to a repository that is in a boundary;
//   - it no longer exists, nothing ties it to a repository, and a boundary is declared: it
//     cannot be said to have been outside;
//   - no folder was recorded for the session at all, and a boundary is declared.
//
// Every run asks again before it reads anything; `ptln boundary add` does at once
// (searchPurgeForBoundary). An answer costs git processes, so it is kept with a fingerprint of
// what it rested on (the boundaries files, the folder's .git entries and markers, whether the
// folder exists, the worktree record) and asked again only when that changes or it is older
// than searchMemberAge. A run that is out of time leaves the rest unknown; a query shows a
// session only when every one of its folders has a current answer that says outside, and asks
// nothing itself.
//
// There is no switch that indexes a boundary's conversations.

const searchUnknown = -1 // not answered in this run's time

// searchMemberAge bounds what the fingerprint cannot see: a worktree registered elsewhere, a
// repository moved.
const searchMemberAge = 10 * time.Minute

// searchAsk is boundaryFor; a variable so a test can count the answers that were not cached.
var searchAsk = boundaryFor

type searchMember struct {
	print string
	state int
	asked int64 // unix seconds
}

// searchMembership answers which state a folder has, from the kept answers where they stand.
type searchMembership struct {
	own      string
	declared bool
	worktree map[string]string // a worktree's folder to its repository
	kept     map[string]searchMember
	fresh    map[string]searchMember // answered in this run, to be kept
	states   map[string]int
	stop     func() bool // nil: every folder is answered
	unknown  int
}

func newSearchMembership(db *sql.DB, stop func() bool) (*searchMembership, error) {
	m := &searchMembership{own: stateDir() + string(os.PathSeparator), declared: boundariesDeclared(), worktree: loadWtIndex(),
		kept: map[string]searchMember{}, fresh: map[string]searchMember{}, states: map[string]int{}, stop: stop}
	rows, err := db.Query(`SELECT folder, print, state, asked FROM membership`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var folder string
		var c searchMember
		if err := rows.Scan(&folder, &c.print, &c.state, &c.asked); err != nil {
			return nil, err
		}
		m.kept[folder] = c
	}
	return m, rows.Err()
}

// searchFolderPrint is the state of everything on disk an answer for folder rests on. It runs
// no git.
func searchFolderPrint(folder string) string {
	print := boundaryFingerprint(resolveDir(folder))
	if _, err := os.Stat(folder); err != nil {
		print += "gone;" + statPrint(wtIndexPath())
	}
	return print
}

// state is the folder's state, or searchUnknown.
func (m *searchMembership) state(folder string) int {
	if st, ok := m.states[folder]; ok {
		return st
	}
	st := searchIndexed
	switch {
	case folder == "":
		if m.declared {
			st = searchBoundary
		}
	case strings.HasPrefix(folder, m.own):
		st = searchOwn
	default:
		print := searchFolderPrint(folder)
		c, have := m.kept[folder]
		current := have && c.print == print
		switch {
		case current && time.Since(time.Unix(c.asked, 0)) < searchMemberAge:
			st = c.state
		case m.stop != nil && m.stop():
			if st = searchUnknown; current {
				st = c.state // only its age: it stands until there is time to ask again
			} else {
				m.unknown++
			}
		default:
			st = m.ask(folder)
			m.fresh[folder] = searchMember{print: print, state: st, asked: time.Now().Unix()}
		}
	}
	m.states[folder] = st
	return st
}

// ask is the answer itself. It may run git.
func (m *searchMembership) ask(folder string) int {
	if b, err := searchAsk(folder); err != nil || b != nil {
		return searchBoundary
	}
	if _, err := os.Stat(folder); err == nil {
		return searchIndexed
	}
	// The folder is gone, and boundaryFor cannot tie a folder that is gone to a repository.
	for _, dir := range ancestors(folder) {
		if repo, ok := m.worktree[dir]; ok {
			if b, err := searchAsk(repo); err != nil || b != nil {
				return searchBoundary
			}
			return searchIndexed
		}
	}
	if m.declared {
		return searchBoundary
	}
	return searchIndexed
}

// of is the state of a session: partyline's own by where it started; else inside a boundary
// when any folder it worked in is; else unknown when any is.
func (m *searchMembership) of(s *searchSource) int {
	if s.folder != "" && strings.HasPrefix(s.folder, m.own) {
		return searchOwn
	}
	folders := s.folders
	if len(folders) == 0 {
		folders = []string{s.folder}
	}
	st := searchIndexed
	for _, f := range folders {
		switch m.state(f) {
		case searchBoundary:
			return searchBoundary
		case searchUnknown:
			st = searchUnknown
		}
	}
	return st
}

// save keeps this run's answers.
func (m *searchMembership) save(db *sql.DB) error {
	if len(m.fresh) == 0 {
		return nil
	}
	// An answer can itself change what answers rest on: a folder found inside a boundary is
	// added to the record of folders seen there. An answer whose fingerprint moved while the
	// run asked is asked once more, now that the record is written, and kept with the new one.
	for folder, c := range m.fresh {
		if print := searchFolderPrint(folder); print != c.print {
			c.print, c.state = print, m.ask(folder)
			m.fresh[folder] = c
		}
	}
	err := searchInTx(db, func(tx *sql.Tx) error {
		for folder, c := range m.fresh {
			if _, err := tx.Exec(`INSERT INTO membership VALUES (?, ?, ?, ?) ON CONFLICT(folder) DO UPDATE SET print = excluded.print, state = excluded.state, asked = excluded.asked`,
				folder, c.print, c.state, c.asked); err != nil {
				return err
			}
		}
		return nil
	})
	for folder, c := range m.fresh {
		m.kept[folder] = c
	}
	m.fresh = map[string]searchMember{}
	return err
}

// searchShown answers, for a query, whether a session with these folders may be shown: every
// folder has a kept answer that still stands and says outside. It asks nothing and runs no git.
func searchShown(db *sql.DB) (func(folder string, folders []string) bool, error) {
	m, err := newSearchMembership(db, func() bool { return true })
	if err != nil {
		return nil, err
	}
	return func(folder string, folders []string) bool {
		return m.of(&searchSource{folder: folder, folders: folders}) == searchIndexed
	}, nil
}

// searchApplyMembership brings every source's state to what its folders' membership is now. A
// source that is no longer to be indexed loses its rows and its title; one that may be indexed
// again is read from the start. One whose membership is unknown is left as it is: a query does
// not show it. purged is how many sessions lost rows.
func searchApplyMembership(db *sql.DB, sources map[string]*searchSource, mem *searchMembership) (purged int, err error) {
	for _, s := range sources {
		st := mem.of(s)
		if st == s.state || st == searchUnknown {
			continue
		}
		had := s.state == searchIndexed
		err := searchInTx(db, func(tx *sql.Tx) error {
			if err := s.forget(tx); err != nil {
				return err
			}
			s.state, s.settled = st, st != searchIndexed
			return s.save(tx)
		})
		if err != nil {
			return purged, err
		}
		if had {
			purged++
		}
	}
	if err := mem.save(db); err != nil {
		return purged, err
	}
	searchCheckpoint(db)
	return purged, nil
}

// searchPurgeForBoundary is what declaring a boundary, or adding a folder to one, does to the
// search index: the conversations of sessions now inside a boundary are removed from it, with
// every folder asked again however long that takes. It waits for the writer that holds the
// lock, which gives it up between chunks (searchSlice). When the index cannot be opened it is
// removed whole, which costs only a rebuild.
func searchPurgeForBoundary(out io.Writer) {
	_ = os.Remove(searchQuarantinePath())
	if _, err := os.Stat(searchIndexPath()); err != nil {
		return
	}
	purged := 0
	_, err := searchLocked(true, func() error {
		db, err := searchOpen()
		if err != nil {
			return err
		}
		defer db.Close()
		sources, err := searchLoadSources(db)
		if err != nil {
			return err
		}
		mem, err := newSearchMembership(db, nil)
		if err != nil {
			return err
		}
		purged, err = searchApplyMembership(db, sources, mem)
		return err
	})
	if err != nil {
		searchRemoveFiles(searchIndexPath())
		fmt.Fprintf(out, "Session search: the index could not be checked (%v), so it was removed; it is rebuilt without this boundary's conversations.\n", err)
		return
	}
	if purged > 0 {
		fmt.Fprintf(out, "Session search: the conversations of %d %s in a boundary were removed from the search index.\n", purged, plural(purged, "session", "sessions"))
	}
}
