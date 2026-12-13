package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

var collectPhones = []mailbox.Recipient{{Route: "phone", Mailbox: true, Enabled: true}}

func collectFixture(t *testing.T) (mailboxSource, *mailbox.Outbox, time.Time) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	now := time.Now().UTC()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	chooseRemoteAccess(t, "claude:session")
	collectFromTheStart(t)
	o := mailbox.NewOutbox(relayDir())
	t.Cleanup(func() { o.Close() })
	return mailboxSource{Path: path, Engine: "claude", ID: "claude:session"}, o, now
}

func collectWrite(t *testing.T, path, text string, appendFile bool) {
	t.Helper()
	flags := os.O_WRONLY | os.O_TRUNC
	if appendFile {
		flags = os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}
func collectRow(id, at, text string) string {
	b, _ := json.Marshal(map[string]any{"uuid": id, "timestamp": at, "type": "assistant", "message": map[string]any{"role": "assistant", "content": text}})
	return string(b) + "\n"
}
func collectRun(t *testing.T, o *mailbox.Outbox, s mailboxSource, now time.Time, budget int64) int64 {
	t.Helper()
	used, err := collectMailboxSource(o, s, collectPhones, now, budget)
	if err != nil {
		t.Fatal(err)
	}
	return used
}
func collectSaved(t *testing.T) []mailbox.Message {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(relayDir(), "outbox.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT body FROM deliveries ORDER BY seq")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []mailbox.Message
	for rows.Next() {
		var b []byte
		var m mailbox.Message
		if err = rows.Scan(&b); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		result = append(result, m)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestMailboxCollectAppendRestartAndPrivacy(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	long := strings.Repeat("message ", 2000)
	first := collectRow("one", at, long)
	collectWrite(t, s.Path, first+collectRow("two", at, "second"), false)
	collectRun(t, o, s, now, int64(len(first)))
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	o = mailbox.NewOutbox(relayDir())
	defer o.Close()
	collectRun(t, o, s, now, mailboxCollectBudget)
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 2 || got[0].ID != "one" || got[0].Text != long || got[1].ID != "two" {
		t.Fatal("message loss, truncation or order")
	}
	for _, path := range []string{relayDir(), filepath.Join(relayDir(), "outbox.sqlite")} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0600)
		if info.IsDir() {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Fatal("permissions", info.Mode())
		}
	}
}

func TestMailboxCollectReplayAfterQueueBeforeCheckpoint(t *testing.T) {
	s, o, now := collectFixture(t)
	row := collectRow("one", now.Format(time.RFC3339Nano), "saved")
	collectWrite(t, s.Path, row, false)
	m, err := mailboxCollectMessages(s, []byte(strings.TrimSpace(row)), 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = o.Queue(m, collectPhones, nil); err != nil {
		t.Fatal(err)
	}
	collectRun(t, o, s, now, mailboxCollectBudget)
	if n, err := o.Backlog(); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestMailboxCollectRewriteGapAndFingerprint(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	collectWrite(t, s.Path, collectRow("", at, "original"), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	// An inode replacement moves the same no-ID row to a different byte offset.
	replacement := s.Path + ".new"
	if err := os.WriteFile(replacement, []byte("{}\n"+collectRow("", at, "original")+collectRow("new", at, "added")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, s.Path); err != nil {
		t.Fatal(err)
	}
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 2 || got[1].ID != "new" {
		t.Fatal("rewrite deduplication or gap failed")
	}
	// New native IDs and no-ID appends survive equal text after rescan.
	collectWrite(t, s.Path, collectRow("another", at, "original")+collectRow("", at, "original"), true)
	collectRun(t, o, s, now, mailboxCollectBudget)
	if n, _ := o.Backlog(); n != 4 {
		t.Fatal("rewrite fingerprint rule", n)
	}
}

func TestMailboxCollectPartialHistoryFilterAndRevision(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	collectWrite(t, s.Path, collectRow("old", now.Add(-31*24*time.Hour).Format(time.RFC3339Nano), "old")+collectRow("one", at, "v1")+`{"uuid":"partial"`, false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	if n, _ := o.Backlog(); n != 1 {
		t.Fatal(n)
	}
	collectWrite(t, s.Path, `,"timestamp":"`+at+`","message":{"role":"user","content":"finished"}}`+"\n"+collectRow("one", at, "v2"), true)
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 3 || got[1].ID != "partial" || got[2].Rev != 2 {
		t.Fatal("partial append or revision failed")
	}
}

// includeDiscoveredMailboxSources turns phone access on for every conversation on disk, for
// tests about the collector's own mechanics.
func includeDiscoveredMailboxSources(t *testing.T, now time.Time) {
	t.Helper()
	for _, s := range discoverMailboxSources(now) {
		if s.ID != "" {
			chooseRemoteAccess(t, s.ID)
		}
	}
	collectFromTheStart(t)
}

// collectFromTheStart forgets when access was turned on, for tests of the collector's own
// mechanics whose fixtures are written with times before the test turned access on.
func collectFromTheStart(t *testing.T) {
	t.Helper()
	if err := os.Remove(remoteAccessSincePath()); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
