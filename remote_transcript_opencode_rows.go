package main

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// opencode keeps every session's messages in one SQLite database, so a conversation is read by
// query, not by file offset. These are the queries that say WHICH rows a session has and in what
// order; remote_transcript_opencode_entries.go reads what a row says. Nothing here reads a
// message's text into memory: a long session costs its ids.
//
// Two generations of tables are read. opencode 1 wrote message and part; opencode 2 writes
// session_message and session_part, leaves the old tables in place, and copies the old messages
// into the new ones under the same id. A message that is in both is read from the new one only.

// ocRow is one message row of a session. Rows are ordered by generation, then by ord (creation
// time in generation 1, seq in generation 2), then by id.
type ocRow struct {
	gen   int
	ord   int64
	id    string
	stamp int64 // newest time_updated of the row and its parts
	parts int
	shown bool // the row has something a phone shows
}

// ocGen is one generation's tables and how to ask them about a message m and its parts p.
type ocGen struct {
	n         int
	msg, part string
	ord       string
	partOf    string // joins p to m
	only      string // narrows m to the rows this generation owns, or ""
	shown     string // whether m has something to show
}

var errOpencodeStore = errors.New("opencode store not recognised")

// Ids are written into queries: sqliteQueryErr takes no arguments.
var opencodeID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func sqlText(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// ocJSON reads one value from a JSON column. A row that is not JSON reads as NULL instead of
// failing the whole query.
func ocJSON(column, path string) string {
	return fmt.Sprintf("CASE WHEN json_valid(%s) THEN json_extract(%s, '%s') END", column, column, path)
}

const ocShownV1 = `COALESCE(CASE WHEN json_valid(m.data) THEN json_extract(m.data, '$.role') END, '') IN ('user', 'assistant') AND EXISTS (
	SELECT 1 FROM part p WHERE p.message_id = m.id AND CASE WHEN json_valid(p.data) THEN
		json_extract(p.data, '$.type') = 'tool' OR (json_extract(p.data, '$.type') = 'text'
			AND COALESCE(json_extract(p.data, '$.text'), '') <> ''
			AND COALESCE(json_extract(p.data, '$.synthetic'), 0) = 0 AND COALESCE(json_extract(p.data, '$.ignored'), 0) = 0)
	ELSE 0 END)`

// An assistant row's parts are in session_part. A message copied from opencode 1 has none and
// carries them in its own content list instead; that list is read only then.
const ocShownV2 = `CASE m.type
	WHEN 'user' THEN COALESCE(CASE WHEN json_valid(m.data) THEN json_extract(m.data, '$.text') END, '') <> ''
	WHEN 'assistant' THEN EXISTS (
		SELECT 1 FROM session_part p WHERE p.session_id = m.session_id AND p.message_id = m.id
			AND (p.type = 'tool' OR (p.type = 'text' AND COALESCE(CASE WHEN json_valid(p.data) THEN json_extract(p.data, '$.text') END, '') <> '')))
		OR (NOT EXISTS (SELECT 1 FROM session_part p WHERE p.session_id = m.session_id AND p.message_id = m.id)
			AND EXISTS (SELECT 1 FROM json_each(CASE WHEN json_valid(m.data) THEN m.data END, '$.content') c WHERE CASE WHEN c.type = 'object' THEN
				json_extract(c.value, '$.type') = 'tool' OR (json_extract(c.value, '$.type') = 'text' AND COALESCE(json_extract(c.value, '$.text'), '') <> '')
			ELSE 0 END))
	ELSE 0 END`

// opencodeGens reports which generations the store at path has. An error means the store could
// not be read at all (missing, locked, not a database).
func opencodeGens(path string) ([]ocGen, error) {
	have := map[string]bool{}
	err := sqliteQueryErr(path, `SELECT name FROM sqlite_master WHERE type = 'table'
		AND name IN ('message', 'part', 'session_message', 'session_part')`, func(r *sql.Rows) error {
		var name string
		if err := r.Scan(&name); err != nil {
			return err
		}
		have[name] = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	var gens []ocGen
	v2 := have["session_message"] && have["session_part"]
	if have["message"] && have["part"] {
		g := ocGen{n: 1, msg: "message", part: "part", ord: "time_created", partOf: "p.message_id = m.id", shown: ocShownV1}
		if v2 {
			g.only = " AND NOT EXISTS (SELECT 1 FROM session_message n WHERE n.id = m.id)"
		}
		gens = append(gens, g)
	}
	if v2 {
		gens = append(gens, ocGen{n: 2, msg: "session_message", part: "session_part", ord: "seq",
			partOf: "p.session_id = m.session_id AND p.message_id = m.id", shown: ocShownV2})
	}
	if len(gens) == 0 {
		return nil, errOpencodeStore
	}
	return gens, nil
}

func (g ocGen) where(session string) string {
	return "m.session_id = " + sqlText(session) + g.only
}

// scan lists the session's rows of this generation from row from on (nil: all of them), oldest
// first. shown asks the store whether each row has something to show; without it no message
// body is touched.
func (g ocGen) scan(path, session string, from *ocRow, shown bool) ([]ocRow, error) {
	expr, bound := "0", ""
	if shown {
		expr = g.shown
	}
	if from != nil {
		bound = fmt.Sprintf(" AND (m.%s, m.id) >= (%d, %s)", g.ord, from.ord, sqlText(from.id))
	}
	var rows []ocRow
	err := sqliteQueryErr(path, fmt.Sprintf(`
		SELECT m.id, m.%[1]s,
		  MAX(m.time_updated, COALESCE((SELECT MAX(p.time_updated) FROM %[2]s p WHERE %[3]s), 0)),
		  (SELECT COUNT(*) FROM %[2]s p WHERE %[3]s), %[4]s
		FROM %[5]s m WHERE %[6]s%[7]s ORDER BY m.%[1]s, m.id`,
		g.ord, g.part, g.partOf, expr, g.msg, g.where(session), bound), func(r *sql.Rows) error {
		row := ocRow{gen: g.n}
		if err := r.Scan(&row.id, &row.ord, &row.stamp, &row.parts, &row.shown); err != nil {
			return err
		}
		if !opencodeID.MatchString(row.id) {
			return errOpencodeStore
		}
		rows = append(rows, row)
		return nil
	})
	return rows, err
}

// count is how many of the session's rows of this generation come before row before (nil: all).
func (g ocGen) count(path, session string, before *ocRow) (n int, err error) {
	bound := ""
	if before != nil {
		bound = fmt.Sprintf(" AND (m.%s, m.id) < (%d, %s)", g.ord, before.ord, sqlText(before.id))
	}
	err = sqliteQueryErr(path, fmt.Sprintf("SELECT COUNT(*) FROM %s m WHERE %s%s", g.msg, g.where(session), bound),
		func(r *sql.Rows) error { return r.Scan(&n) })
	return n, err
}

// opencodeRows lists a session's rows from row from on, and counts the rows before it. With a
// nil from it lists every row.
func opencodeRows(path, session string, gens []ocGen, from *ocRow, shown bool) (rows []ocRow, before int, err error) {
	for _, g := range gens {
		if from != nil && g.n <= from.gen {
			bound := from
			if g.n < from.gen {
				bound = nil
			}
			n, err := g.count(path, session, bound)
			if err != nil {
				return nil, 0, err
			}
			before += n
			if g.n < from.gen {
				continue
			}
		}
		var start *ocRow
		if from != nil && g.n == from.gen {
			start = from
		}
		more, err := g.scan(path, session, start, shown)
		if err != nil {
			return nil, 0, err
		}
		rows = append(rows, more...)
	}
	return rows, before, nil
}
