package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
)

// Asking the index. What a person types is never query syntax: every word and every quoted
// phrase is written as an FTS5 string, and the whole expression is a bound parameter.

type searchQuery struct {
	Words   string
	Engine  string
	Project string // an absolute folder: sessions in it or below it
	Since   time.Time
	Until   time.Time
	Limit   int  // sessions
	Prefix  bool // the last word matches as a prefix (a search box being typed into)
}

// searchHit is one session that matched, with its best match.
type searchHit struct {
	Engine     string    `json:"engine"`
	Session    string    `json:"session"`
	Folder     string    `json:"folder"`
	Title      string    `json:"title"`
	LastActive time.Time `json:"last_active"`
	Matches    int       `json:"matches"` // messages that matched, of the best searchScan
	Role       string    `json:"role"`    // who said the best match: user, assistant or tool
	At         time.Time `json:"at"`
	Excerpt    string    `json:"excerpt"`
	// Highlights are the matched stretches of Excerpt, as [start, end) byte offsets.
	Highlights [][2]int `json:"highlights"`
	Score      float64  `json:"score"` // BM25 of the best match; lower is better
	row        int64
	folders    []string
}

// searchScan is how many of the best-ranked messages are grouped into sessions.
const searchScan = 5000

var errSearchNoWords = errors.New("nothing to search for: give at least one word with a letter or a digit in it")

// searchTerms splits what was typed into words and quoted phrases. A quote that is never
// closed runs to the end. A term with no letter or digit in it would match nothing and is dropped.
func searchTerms(words string) (terms []string, lastQuoted bool) {
	var cur strings.Builder
	quoted := false
	flush := func(wasQuoted bool) {
		term := strings.TrimSpace(cur.String())
		cur.Reset()
		if strings.IndexFunc(term, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			return
		}
		terms, lastQuoted = append(terms, term), wasQuoted
	}
	for _, r := range words {
		switch {
		case r == '"':
			flush(quoted)
			quoted = !quoted
		case r == 0:
		case !quoted && unicode.IsSpace(r):
			flush(false)
		default:
			cur.WriteRune(r)
		}
	}
	flush(quoted)
	return terms, lastQuoted
}

// searchMatchExpr is the FTS5 expression for what was typed: every term must match, a quoted
// term as a phrase. Each term is an FTS5 string, in which nothing but the doubled quote is
// special, so `*`, `NEAR`, `OR`, `-` and `:` are only text.
func searchMatchExpr(words string, prefix bool) (string, error) {
	terms, lastQuoted := searchTerms(words)
	if len(terms) == 0 {
		return "", errSearchNoWords
	}
	parts := make([]string, len(terms))
	for i, t := range terms {
		parts[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	if prefix && !lastQuoted {
		parts[len(parts)-1] += "*"
	}
	return strings.Join(parts, " "), nil
}

// searchSessions answers q: the sessions with a matching message, best match first. What was
// said comes before a row that only names tool calls (a command that mentions a word says less
// about where it was discussed), then the better BM25 score, then the later message. allowed is asked for each
// session's folder; one it refuses is left out (search_member.go).
func searchSessions(ctx context.Context, db *sql.DB, q searchQuery, allowed func(folder string, folders []string) bool) ([]searchHit, error) {
	expr, err := searchMatchExpr(q.Words, q.Prefix)
	if err != nil {
		return nil, err
	}
	where, args := "messages_fts MATCH ? AND s.state = 0", []any{expr}
	if q.Engine != "" {
		where, args = where+" AND s.engine = ?", append(args, q.Engine)
	}
	if q.Project != "" {
		under := strings.TrimRight(q.Project, "/") + "/"
		// length() counts characters, as substr() does: a path is not only ASCII.
		where, args = where+" AND (s.folder = ? OR substr(s.folder, 1, length(?)) = ?)", append(args, strings.TrimRight(q.Project, "/"), under, under)
	}
	if !q.Since.IsZero() {
		where, args = where+" AND m.at >= ?", append(args, q.Since.UnixMilli())
	}
	if !q.Until.IsZero() {
		where, args = where+" AND m.at < ?", append(args, q.Until.UnixMilli())
	}
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, s.engine, s.session, s.folder, s.title, s.mtime, s.folders, m.id, m.role, m.at, messages_fts.rank
		FROM messages_fts JOIN messages m ON m.id = messages_fts.rowid JOIN sources s ON s.id = m.source
		WHERE `+where+` ORDER BY m.role = 'tool', messages_fts.rank, m.at DESC LIMIT ?`, append(args, searchScan)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	by := map[int64]*searchHit{}
	var order []*searchHit
	for rows.Next() {
		var source, mtime, at int64
		var h searchHit
		var folders string
		if err := rows.Scan(&source, &h.Engine, &h.Session, &h.Folder, &h.Title, &mtime, &folders, &h.row, &h.Role, &at, &h.Score); err != nil {
			return nil, err
		}
		if have := by[source]; have != nil {
			have.Matches++
			continue
		}
		_ = json.Unmarshal([]byte(folders), &h.folders)
		h.Title = searchPlain(h.Title)
		h.Matches, h.At = 1, time.UnixMilli(at)
		h.LastActive = time.Unix(0, mtime)
		if h.Engine == "opencode" {
			h.LastActive = time.UnixMilli(mtime)
		}
		by[source] = &h
		order = append(order, &h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Rows came best first, so order is already by each session's best match.
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	out := make([]searchHit, 0, min(limit, len(order)))
	for _, h := range order {
		if len(out) == limit {
			break
		}
		// The session is shown only when every folder it worked in is known to be outside every
		// boundary (searchShown): the rows of one not yet purged are not shown.
		if allowed != nil && !allowed(h.Folder, h.folders) {
			continue
		}
		var marked string
		if err := db.QueryRowContext(ctx, `SELECT snippet(messages_fts, 0, char(1), char(2), '…', 24) FROM messages_fts WHERE messages_fts MATCH ? AND rowid = ?`, expr, h.row).Scan(&marked); err != nil {
			return nil, err
		}
		h.Excerpt, h.Highlights = searchExcerpt(marked)
		out = append(out, *h)
	}
	return out, nil
}

// searchExcerpt turns a snippet with its match markers into one line of text and the matched
// stretches of it. Control characters never reach a terminal from here.
func searchExcerpt(marked string) (string, [][2]int) {
	var out strings.Builder
	highlights := [][2]int{}
	start, space := -1, false
	for _, r := range marked {
		switch {
		case r == 1:
			start = out.Len()
			if space && out.Len() > 0 {
				out.WriteByte(' ')
				start++
			}
			space = false
		case r == 2:
			if start >= 0 && out.Len() > start {
				highlights = append(highlights, [2]int{start, out.Len()})
			}
			start = -1
		case searchInvisible(r):
		case unicode.IsSpace(r) || unicode.IsControl(r):
			space = true
		default:
			if space && out.Len() > 0 {
				out.WriteByte(' ')
			}
			space = false
			out.WriteRune(r)
		}
	}
	return out.String(), highlights
}

// searchInvisible reports the characters that change how the text around them is laid out
// without being seen: the bidirectional controls and the zero-width ones. A title or an excerpt
// is shown without them, so stored text cannot reorder or hide what is on screen.
func searchInvisible(r rune) bool {
	switch {
	case r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return r == 0xFEFF || r == 0x061C || r == 0x00AD
}

// searchPlain is s without invisible and control characters.
func searchPlain(s string) string {
	return strings.Map(func(r rune) rune {
		if searchInvisible(r) || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
