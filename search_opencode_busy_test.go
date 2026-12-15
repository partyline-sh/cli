package main

import (
	"fmt"
	"testing"
	"time"
)

// An opencode session being written now, and indexed before, is read again once it has been quiet
// for a minute, not on every change: until then a search finds what it said when it was last read.
func TestSearchWaitsForABusyOpencodeSession(t *testing.T) {
	f := newSearchFixture(t)
	now := time.Now().UnixMilli()
	before := now - 5*time.Minute.Milliseconds() // read five minutes ago: the index is not far behind
	sqliteFixture(t, opencodeDB(f.home), append(append([]string{}, ocSchemaV2...),
		`INSERT INTO session_v2 VALUES ('b', NULL, '/work/b', 'B', 1, 1000, NULL)`,
		fmt.Sprintf(`INSERT INTO session_message VALUES ('b1', 'b', 'user', 1, %d, %d, '{"text":"about the osprey"}')`, before, before),
	)...)
	f.run()
	ocExec(t, f.home, fmt.Sprintf(`INSERT INTO session_message VALUES ('b2', 'b', 'user', 2, %d, %d, '{"text":"and the kestrel"}')`, now, now))
	if f.run(); searchSessionsOf(f.find("kestrel")) != "" || searchSessionsOf(f.find("osprey")) != "opencode:b" {
		t.Fatalf("a session written a moment ago was read again: %q", f.rows())
	}
	quiet := now - searchOpencodeQuiet.Milliseconds() - 1000
	ocExec(t, f.home, fmt.Sprintf(`UPDATE session_message SET time_created = %d, time_updated = %d WHERE id = 'b2'`, quiet, quiet))
	if f.run(); searchSessionsOf(f.find("kestrel")) != "opencode:b" || searchSessionsOf(f.find("osprey")) != "opencode:b" {
		t.Fatalf("a session quiet for a minute was not read again: %q", f.rows())
	}
}

// opencode's session list is read from its database once per change to the database: asked again
// with nothing written, the list is the one read before.
func TestOpencodeSessionsReadOncePerChange(t *testing.T) {
	home := t.TempDir()
	sqliteFixture(t, opencodeDB(home), append(append([]string{}, ocSchemaV2...),
		`INSERT INTO session_v2 VALUES ('a', NULL, '/work/a', 'Fix the parser', 1, 1000, NULL)`)...)
	reads := func() int {
		opencodeListCache.mu.Lock()
		defer opencodeListCache.mu.Unlock()
		return opencodeListCache.reads
	}
	start := reads()
	for i := 0; i < 3; i++ {
		if ss := opencodeSessions(home); len(ss) != 1 || ss[0].Title != "Fix the parser" {
			t.Fatalf("sessions: %+v", ss)
		}
	}
	if n := reads() - start; n != 1 {
		t.Fatalf("read %d times with nothing written, want 1", n)
	}
	// Within the same second, as on a disk with whole-second mtimes: the change counter differs.
	ocExec(t, home, `UPDATE session_v2 SET title = 'Fix the lexer' WHERE id = 'a'`)
	if ss := opencodeSessions(home); len(ss) != 1 || ss[0].Title != "Fix the lexer" || reads()-start != 2 {
		t.Fatalf("after a write: %+v, %d reads", ss, reads()-start)
	}
}
