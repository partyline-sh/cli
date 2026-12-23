package main

import (
	"database/sql"
	"strings"
	"time"
)

// What one turn of a conversation becomes in the index.

// searchTextCap is how much of one message is kept, in bytes.
const searchTextCap = 4000

type searchRow struct {
	role string // user, assistant, or tool
	at   int64  // unix milliseconds; 0 when the turn carries no time
	text string
}

// searchTitle is a session's title as the index keeps it.
func searchTitle(title string) string {
	return trunc(searchRedact(strings.Join(strings.Fields(title), " ")), 160)
}

// searchRows is the rows of one turn: what was said, and one row naming the tools it called.
// Text is redacted (search_redact.go) and then cut, in that order.
func searchRows(engine string, e transcriptEntry) []searchRow {
	var at int64
	if t := parseTime(e.when); !t.IsZero() {
		at = t.UnixMilli()
	}
	var out []searchRow
	text := strings.TrimSpace(e.Text)
	if e.Role == "user" && (engine == "codex" && mailboxCodexMeta(text) || engine == "claude" && isBoilerplateTitle(text)) {
		text = "" // written by the engine or by partyline, not by the person
	}
	if text != "" {
		out = append(out, searchRow{role: e.Role, at: at, text: transcriptCut(searchRedact(text), searchTextCap)})
	}
	var tools []string
	for _, tool := range e.Tools {
		line := tool.Name
		if tool.safe != "" {
			line += " " + tool.safe
		}
		if line != "" {
			tools = append(tools, line)
		}
	}
	if len(tools) > 0 {
		out = append(out, searchRow{role: "tool", at: at, text: transcriptCut(strings.Join(tools, "\n"), searchTextCap)})
	}
	return out
}

// searchInsert adds a source's rows. A row with no time takes fallback.
func searchInsert(x searchExec, source int64, rows []searchRow, fallback time.Time) error {
	for _, r := range rows {
		if r.at == 0 {
			r.at = fallback.UnixMilli()
		}
		if _, err := x.Exec(`INSERT INTO messages (source, role, at, text) VALUES (?, ?, ?, ?)`, source, r.role, r.at, r.text); err != nil {
			return err
		}
	}
	return nil
}

// searchReplaceRows makes a source's rows rows, as forgetting them all and inserting rows would,
// writing only the difference: the rows it has that are not in rows are deleted, and those of
// rows it does not have are inserted. Every insert and delete costs a full-text index update, and
// a delete one that rewrites the pages the row's words were on (secure-delete).
func searchReplaceRows(tx *sql.Tx, source int64, rows []searchRow, fallback time.Time) error {
	have := map[searchRow][]int64{}
	q, err := tx.Query(`SELECT id, role, at, text FROM messages WHERE source = ?`, source)
	if err != nil {
		return err
	}
	for q.Next() {
		var id int64
		var r searchRow
		if err := q.Scan(&id, &r.role, &r.at, &r.text); err != nil {
			_ = q.Close()
			return err
		}
		have[r] = append(have[r], id)
	}
	if err := q.Close(); err != nil {
		return err
	}
	var add []searchRow
	for _, r := range rows {
		if r.at == 0 {
			r.at = fallback.UnixMilli()
		}
		if ids := have[r]; len(ids) > 0 {
			have[r] = ids[1:]
			continue
		}
		add = append(add, r)
	}
	removed := false
	for _, ids := range have {
		for _, id := range ids {
			if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, id); err != nil {
				return err
			}
			removed = true
		}
	}
	if removed {
		if err := searchRemoved(tx); err != nil {
			return err
		}
	}
	return searchInsert(tx, source, add, fallback)
}
