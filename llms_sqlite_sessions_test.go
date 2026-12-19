package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sqliteFixture(t *testing.T, path string, stmts ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
}

func TestOpencodeSessions(t *testing.T) {
	home := t.TempDir()
	sqliteFixture(t, opencodeDB(home),
		`CREATE TABLE session (id text PRIMARY KEY, parent_id text, directory text NOT NULL, title text NOT NULL, time_updated integer NOT NULL, time_archived integer)`,
		`CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, data text NOT NULL)`,
		`CREATE TABLE part (id text PRIMARY KEY, message_id text NOT NULL, session_id text NOT NULL, time_created integer NOT NULL, data text NOT NULL)`,
		`INSERT INTO session VALUES ('ses_a', NULL, '/repo/a', 'Fix the parser', 2000, NULL)`,
		`INSERT INTO session VALUES ('ses_b', NULL, '/repo/b', 'New session - 2026-11-01T00:00:00Z', 1000, NULL)`,
		`INSERT INTO session VALUES ('ses_child', 'ses_a', '/repo/a', 'subagent', 3000, NULL)`,
		`INSERT INTO session VALUES ('ses_old', NULL, '/repo/c', 'archived', 4000, 5000)`,
		`INSERT INTO message VALUES ('m1', 'ses_b', '{"role":"assistant"}')`,
		`INSERT INTO message VALUES ('m2', 'ses_b', '{"role":"user"}')`,
		`INSERT INTO part VALUES ('p1', 'm1', 'ses_b', 1, '{"type":"text","text":"hello from the model"}')`,
		`INSERT INTO part VALUES ('p2', 'm2', 'ses_b', 2, '{"type":"text","text":"add a jobs page"}')`,
	)
	ss := opencodeSessions(home)
	if len(ss) != 2 {
		t.Fatalf("want 2 top-level, unarchived sessions, got %+v", ss)
	}
	if ss[0].ID != "ses_a" || ss[0].Title != "Fix the parser" || ss[0].Cwd != "/repo/a" || ss[0].LastActive.UnixMilli() != 2000 {
		t.Fatalf("first: %+v", ss[0])
	}
	if ss[1].Title != "add a jobs page" || strings.Join(ss[1].resumeArgv, " ") != "opencode --session ses_b" || ss[1].resumeDir != "/repo/b" {
		t.Fatalf("untitled session should use the first user text: %+v", ss[1])
	}
	if files, ok := sessionFiles(ss[0]); ok || files != nil {
		t.Fatal("a shared-database session must not be movable to the trash")
	}
}

func TestGooseSessions(t *testing.T) {
	home := t.TempDir()
	sqliteFixture(t, gooseDB(home),
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', user_set_name BOOLEAN DEFAULT FALSE, session_type TEXT NOT NULL DEFAULT 'user', working_dir TEXT NOT NULL, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE messages (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL, role TEXT NOT NULL, content_json TEXT NOT NULL, created_timestamp INTEGER NOT NULL)`,
		`INSERT INTO sessions VALUES ('20261201_1', 'my name', 'goose summary', 1, 'user', '/repo/g', '2026-12-01 10:00:00')`,
		`INSERT INTO sessions VALUES ('20261201_2', '', '', 0, 'user', '/repo/h', '2026-12-01 09:00:00')`,
		`INSERT INTO sessions VALUES ('20261201_3', '', 'nightly', 0, 'scheduled', '/repo/h', '2026-12-01 11:00:00')`,
		`INSERT INTO messages (session_id, role, content_json, created_timestamp) VALUES ('20261201_2', 'user', '[{"type":"text","text":"tidy the README"}]', 1)`,
	)
	ss := gooseSessions(home)
	if len(ss) != 2 {
		t.Fatalf("want 2 user sessions, got %+v", ss)
	}
	if ss[0].Title != "my name" || ss[0].LastActive.UTC().Format("15:04") != "10:00" {
		t.Fatalf("named session: %+v", ss[0])
	}
	if ss[1].Title != "tidy the README" || strings.Join(ss[1].resumeArgv, " ") != "goose session --resume --session-id 20261201_2" {
		t.Fatalf("unnamed session: %+v", ss[1])
	}
}

// A missing store, or one with a schema we do not know, lists nothing instead of failing.
func TestSQLiteSessionStoresTolerateMissingOrUnknown(t *testing.T) {
	home := t.TempDir()
	if len(opencodeSessions(home)) != 0 || len(gooseSessions(home)) != 0 {
		t.Fatal("missing stores listed sessions")
	}
	sqliteFixture(t, opencodeDB(home), `CREATE TABLE unrelated (x int)`)
	if len(opencodeSessions(home)) != 0 {
		t.Fatal("unknown schema listed sessions")
	}
	if _, err := os.Stat(gooseDB(home)); err == nil {
		t.Fatal("reading created goose's database")
	}
}

// opencode 2 writes session_v2 and session_message beside the tables opencode 1 left; both are listed.
func TestOpencodeSessionsFromBothGenerations(t *testing.T) {
	home := t.TempDir()
	sqliteFixture(t, opencodeDB(home),
		`CREATE TABLE session (id text PRIMARY KEY, parent_id text, directory text NOT NULL, title text NOT NULL, time_updated integer NOT NULL, time_archived integer)`,
		`CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, data text NOT NULL)`,
		`CREATE TABLE part (id text PRIMARY KEY, message_id text NOT NULL, session_id text NOT NULL, time_created integer NOT NULL, data text NOT NULL)`,
		`CREATE TABLE session_v2 (id text PRIMARY KEY, parent_id text, directory text, title text, time_updated integer, time_archived integer)`,
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text, type text, seq integer, data text)`,
		`INSERT INTO session VALUES ('ses_old', NULL, '/repo/old', 'From version one', 1000, NULL)`,
		`INSERT INTO session VALUES ('ses_both', NULL, '/repo/both', 'stale copy', 1500, NULL)`,
		`INSERT INTO session_v2 VALUES ('ses_new', NULL, '/repo/new', 'New session - 2026-12-06T00:00:00Z', 3000, NULL)`,
		`INSERT INTO session_v2 VALUES ('ses_both', NULL, '/repo/both', 'current copy', 2500, NULL)`,
		`INSERT INTO session_v2 VALUES ('ses_sub', 'ses_new', '/repo/new', 'subagent', 4000, NULL)`,
		`INSERT INTO session_v2 VALUES ('ses_gone', NULL, '/repo/gone', 'archived', 5000, 6000)`,
		`INSERT INTO session_message VALUES ('m1', 'ses_new', 'system', 1, '{"text":"not the person"}')`,
		`INSERT INTO session_message VALUES ('m2', 'ses_new', 'user', 2, '{"text":"add a usage page"}')`,
		`INSERT INTO session_message VALUES ('m3', 'ses_new', 'user', 3, '{"text":"second thing typed"}')`,
	)
	ss := opencodeSessions(home)
	var got []string
	for _, s := range ss {
		got = append(got, s.ID+"="+s.Title)
	}
	if want := "ses_new=add a usage page ses_both=current copy ses_old=From version one"; strings.Join(got, " ") != want {
		t.Fatalf("got %q, want %q", strings.Join(got, " "), want)
	}
	if strings.Join(ss[0].resumeArgv, " ") != "opencode --session ses_new" || ss[0].resumeDir != "/repo/new" {
		t.Fatalf("resume: %+v", ss[0])
	}
}
