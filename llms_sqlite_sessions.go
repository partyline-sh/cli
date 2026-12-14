package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// opencode and goose keep every session in one SQLite database each, not a file per session, so
// the session manager reads them with a short read-only query. A schema we do not recognise, a
// locked database or a missing table yields no sessions rather than an error: the list must open
// whatever one engine's store looks like this week. Neither store has a per-session file, so
// these sessions cannot be moved to the trash (sessionFiles returns false), the same as llm's.

// sqliteReadOnly opens path for reading without creating it or taking a write lock.
func sqliteReadOnly(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(300)"}
	return sql.Open("sqlite", u.String())
}

func sqliteQuery(path, query string, scan func(*sql.Rows) error, args ...any) {
	_ = sqliteQueryErr(path, query, scan, args...)
}

// sqliteQueryErr is sqliteQuery for a caller that says why a store could not be read.
func sqliteQueryErr(path, query string, scan func(*sql.Rows) error, args ...any) error {
	db, err := sqliteReadOnly(path)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func opencodeDB(home string) string {
	return filepath.Join(home, ".local", "share", "opencode", "opencode.db")
}

// opencodeSessions lists top-level opencode sessions (subagent sessions have a parent and are
// part of their parent's conversation; archived ones are hidden as opencode hides them). A title
// opencode never set ("New session - <time>") falls back to the first thing the person typed.
//
// opencode 2 keeps sessions in session_v2 and their messages in session_message, in the same
// file, and leaves the tables opencode 1 wrote in place. Both are read: a store that was upgraded
// holds old sessions in one and new ones in the other. A table that is not there yields nothing.
func opencodeSessions(home string) []aiSession {
	path := opencodeDB(home)
	return opencodeListCache.get(path, func() []aiSession { return opencodeSessionsRead(path) })
}

// opencodeUntitled is, in SQL, the titles opencodeSessionsRead replaces with the first thing the
// person typed: none, blank (by Go's unicode.IsSpace), or opencode's "New session - <time>". Only
// those rows run the subquery that finds that text, which reads every message of the session.
const opencodeUntitled = `s.title IS NULL OR substr(s.title, 1, 14) = 'New session - ' OR trim(s.title, ' ' || char(9, 10, 11, 12, 13, 133, 160, 5760, 8192, 8193, 8194, 8195, 8196, 8197, 8198, 8199, 8200, 8201, 8202, 8232, 8233, 8239, 8287, 12288)) = ''`

func opencodeSessionsRead(path string) []aiSession {
	var out []aiSession
	seen := map[string]bool{}
	add := func(r *sql.Rows) error {
		var id, dir, title, first string
		var updated int64
		if err := r.Scan(&id, &dir, &title, &updated, &first); err != nil {
			return err
		}
		if seen[id] {
			return nil
		}
		seen[id] = true
		if strings.HasPrefix(title, "New session - ") || strings.TrimSpace(title) == "" {
			title = first
		}
		out = append(out, aiSession{
			Tool: "opencode", ID: id, Cwd: dir, Title: cleanTitle(title), LastActive: time.UnixMilli(updated),
			storePath: path, resumeDir: dir, resumeArgv: []string{"opencode", "--session", id},
		})
		return nil
	}
	sqliteQuery(path, `
		SELECT s.id, COALESCE(s.directory, ''), COALESCE(s.title, ''), s.time_updated,
		  CASE WHEN `+opencodeUntitled+` THEN COALESCE((SELECT json_extract(m.data, '$.text') FROM session_message m
		    WHERE m.session_id = s.id AND m.type = 'user'
		    ORDER BY m.seq, m.id LIMIT 1), '') ELSE '' END
		FROM session_v2 s
		WHERE s.parent_id IS NULL AND s.time_archived IS NULL
		ORDER BY s.time_updated DESC LIMIT 500`, add)
	sqliteQuery(path, `
		SELECT s.id, s.directory, s.title, s.time_updated,
		  CASE WHEN `+opencodeUntitled+` THEN COALESCE((SELECT json_extract(p.data, '$.text') FROM part p JOIN message m ON m.id = p.message_id
		    WHERE p.session_id = s.id AND json_extract(m.data, '$.role') = 'user'
		      AND json_extract(p.data, '$.type') = 'text'
		    ORDER BY p.time_created, p.id LIMIT 1), '') ELSE '' END
		FROM session s
		WHERE s.parent_id IS NULL AND s.time_archived IS NULL
		ORDER BY s.time_updated DESC LIMIT 500`, add)
	sort.SliceStable(out, func(a, b int) bool { return out[a].LastActive.After(out[b].LastActive) })
	return out
}

func gooseDB(home string) string {
	return filepath.Join(home, ".local", "share", "goose", "sessions", "sessions.db")
}

// gooseSessions lists goose's interactive sessions (session_type 'user'; scheduled and sub-agent
// runs are not conversations a person resumes). The title is the name the person set, then
// goose's own description, then the first user message.
func gooseSessions(home string) []aiSession {
	path := gooseDB(home)
	var out []aiSession
	sqliteQuery(path, `
		SELECT s.id, s.working_dir, s.name, s.user_set_name, s.description, CAST(s.updated_at AS TEXT),
		  COALESCE((SELECT m.content_json FROM messages m WHERE m.session_id = s.id AND m.role = 'user'
		    ORDER BY m.created_timestamp, m.id LIMIT 1), '')
		FROM sessions s
		WHERE s.session_type = 'user'
		ORDER BY s.updated_at DESC LIMIT 500`, func(r *sql.Rows) error {
		var id, dir, name, desc, updated, first string
		var userNamed sql.NullBool
		if err := r.Scan(&id, &dir, &name, &userNamed, &desc, &updated, &first); err != nil {
			return err
		}
		title := desc
		if userNamed.Bool && strings.TrimSpace(name) != "" {
			title = name
		}
		if strings.TrimSpace(title) == "" {
			title = gooseFirstText(first)
		}
		out = append(out, aiSession{
			Tool: "goose", ID: id, Cwd: dir, Title: cleanTitle(title), LastActive: gooseTime(updated),
			storePath: path, resumeDir: dir, resumeArgv: []string{"goose", "session", "--resume", "--session-id", id},
		})
		return nil
	})
	return out
}

// gooseFirstText pulls the text out of a goose message's content list.
func gooseFirstText(contentJSON string) string {
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal([]byte(contentJSON), &parts) != nil {
		return ""
	}
	for _, p := range parts {
		if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
			return p.Text
		}
	}
	return ""
}

// goose stores SQLite CURRENT_TIMESTAMP (UTC, "2006-01-02 15:04:05") or RFC 3339.
func gooseTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339Nano, "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, strings.TrimSpace(s), time.UTC); err == nil {
			return t
		}
	}
	return time.Time{}
}
