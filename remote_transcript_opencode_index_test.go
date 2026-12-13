package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func ocExec(t *testing.T, home string, stmts ...string) {
	t.Helper()
	sqliteFixture(t, opencodeDB(home), stmts...)
}

// ocTurns is turns [from, to) of a session: a person's message on even numbers, an answer on odd.
func ocTurns(session string, from, to int) []string {
	var stmts []string
	for i := from; i < to; i++ {
		id := fmt.Sprintf("msg_%04d", i)
		if i%2 == 0 {
			stmts = append(stmts, ocMessage(session, id, "user", i, map[string]any{"text": fmt.Sprintf("turn %d", i)}))
			continue
		}
		stmts = append(stmts, ocMessage(session, id, "assistant", i, map[string]any{"content": []any{}}),
			ocPartRow(session, id, 0, "text", map[string]any{"type": "text", "text": fmt.Sprintf("turn %d", i)}))
	}
	return stmts
}

func TestOpencodeTranscriptIndexTailDeltaAndPages(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	ocExec(t, home, append(append([]string{}, ocSchemaV2...), ocTurns("ses_a", 0, 250)...)...)
	s := ocState(t, home, "ses_a")
	if s.total != 250 || s.dropped != 50 {
		t.Fatalf("total %d dropped %d", s.total, s.dropped)
	}
	var cursor transcriptPeerCursor
	v := s.view(&cursor)
	if v.Mode != "tail" || v.Entries[len(v.Entries)-1].Index != 249 || v.Entries[len(v.Entries)-1].Text != "turn 249" {
		t.Fatalf("tail: %s %v", v.Mode, indexes(v.Entries))
	}

	// Nothing changed: an empty delta, byte-identical each time so the channel dedupes it.
	a, _ := json.Marshal(ocState(t, home, "ses_a").view(&cursor))
	b, _ := json.Marshal(ocState(t, home, "ses_a").view(&cursor))
	if string(a) != string(b) || !strings.Contains(string(a), `"mode":"delta","entries":[]`) {
		t.Fatalf("idle views: %s / %s", a, b)
	}

	// New turns arrive as a delta based on the phone's version.
	ocExec(t, home, append(ocTurns("ses_a", 250, 251),
		ocMessage("ses_a", "msg_0251", "assistant", 251, map[string]any{"content": []any{}}),
		ocPartRow("ses_a", "msg_0251", 0, "tool", ocTool("shell", "running", map[string]any{"command": "go test"})))...)
	v = ocState(t, home, "ses_a").view(&cursor)
	if v.Mode != "delta" || v.Total != 252 || fmt.Sprint(indexes(v.Entries)) != "[250 251]" || v.Entries[1].Tools[0].Status != "running" {
		t.Fatalf("append: %s total %d %v", v.Mode, v.Total, indexes(v.Entries))
	}

	// A row rewritten in place is in the next delta: the tool finished and the answer began.
	ocExec(t, home,
		`UPDATE session_part SET time_updated = 5000, data = `+ocData(ocTool("shell", "completed", map[string]any{"command": "go test"}))+` WHERE message_id = 'msg_0251'`,
		ocPartRow("ses_a", "msg_0251", 1, "text", map[string]any{"type": "text", "text": "All pass."}))
	v = ocState(t, home, "ses_a").view(&cursor)
	if v.Mode != "delta" || fmt.Sprint(indexes(v.Entries)) != "[251]" || v.Entries[0].Tools[0].Status != "ok" || v.Entries[0].Text != "All pass." {
		t.Fatalf("edit: %s %+v", v.Mode, v.Entries)
	}

	// Only rows that are new, restamped or newest are read again: a row far back whose stamp did
	// not move is not, which is what keeps a long session cheap while it is being written.
	ocExec(t, home, `UPDATE session_message SET data = '{"text":"rewritten without a stamp"}' WHERE id = 'msg_0100'`)
	if v = ocState(t, home, "ses_a").view(&cursor); v.Mode != "delta" || len(v.Entries) != 0 {
		t.Fatalf("an unstamped row was read again: %s %v", v.Mode, indexes(v.Entries))
	}

	// A phone with a cursor from another conversation, or from a later version, gets the tail.
	stale := transcriptPeerCursor{Conversation: "another", Epoch: cursor.Epoch, Version: cursor.Version}
	if v = ocState(t, home, "ses_a").view(&stale); v.Mode != "tail" || stale.Conversation != cursor.Conversation {
		t.Fatalf("stale cursor: %s", v.Mode)
	}

	// Older turns are read from the store by index, a page at a time.
	s = ocState(t, home, "ses_a")
	page, err := s.page(s.dropped)
	if err != nil || len(page) != 52 || page[0].Index != 0 || page[51].Index != 51 || page[51].Text != "turn 51" {
		t.Fatalf("page before %d: %v %v", s.dropped, err, indexes(page))
	}
	page, err = s.page(40)
	if err != nil || fmt.Sprint(indexes(page)) != fmt.Sprint(seq(0, 40)) {
		t.Fatalf("first page: %v %v", err, indexes(page))
	}
	if page, err = s.page(0); err != nil || len(page) != 0 {
		t.Fatalf("page before the start: %v %v", err, page)
	}
}

func seq(from, to int) []int {
	out := []int{}
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}

// opencode's undo removes rows. Every later index then names a different turn, so the session
// becomes a new conversation and no phone merges the old indexes into it.
func TestOpencodeTranscriptRemovedRowStartsNewConversation(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	ocExec(t, home, append(append([]string{}, ocSchemaV2...), ocTurns("ses_a", 0, 6)...)...)
	first := ocState(t, home, "ses_a")
	ocExec(t, home, `DELETE FROM session_message WHERE id = 'msg_0002'`, `DELETE FROM session_part WHERE message_id = 'msg_0003'`)
	second := ocState(t, home, "ses_a")
	if second.conversation == first.conversation || second.total != 4 || ocTexts(second.entries) != "user:turn 0|assistant:turn 1|user:turn 4|assistant:turn 5" {
		t.Fatalf("after a removal: same name %v, total %d, %s", second.conversation == first.conversation, second.total, ocTexts(second.entries))
	}
	var cursor transcriptPeerCursor
	first.view(&cursor)
	if v := second.view(&cursor); v.Mode != "tail" {
		t.Fatalf("a phone holding the old conversation got a %s", v.Mode)
	}
}

func TestOpencodeTranscriptMissingOrLockedStore(t *testing.T) {
	freshTranscriptCache(t)
	old := opencodeRetry
	opencodeRetry = 0
	t.Cleanup(func() { opencodeRetry = old })
	home := t.TempDir()
	if s, reason := opencodeTranscriptState(opencodeDB(home), "ses_a"); s != nil || reason == "" {
		t.Fatalf("missing store: %v %q", s, reason)
	}
	ocExec(t, home, append(append([]string{}, ocSchemaV2...), ocTurns("ses_a", 0, 2)...)...)

	// Another process holds the database: no conversation and a reason, and no error.
	db, err := sql.Open("sqlite", opencodeDB(home))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	if s, reason := opencodeTranscriptState(opencodeDB(home), "ses_a"); s != nil || reason != "opencode store could not be read" {
		t.Fatalf("locked store: %v %q", s, reason)
	}
	if _, err = db.Exec("COMMIT"); err != nil {
		t.Fatal(err)
	}
	s := ocState(t, home, "ses_a")
	if ocTexts(s.entries) != "user:turn 0|assistant:turn 1" {
		t.Fatalf("after the lock: %s", ocTexts(s.entries))
	}

	// Locked again once the conversation is held: the turns already read are still served.
	if _, err = db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	if held, reason := opencodeTranscriptState(opencodeDB(home), "ses_a"); held == nil || held.version != s.version || ocTexts(held.entries) != ocTexts(s.entries) {
		t.Fatalf("locked while held: %v %q", held, reason)
	}
	if _, err = db.Exec("COMMIT"); err != nil {
		t.Fatal(err)
	}

	// A file that is not an opencode database, and a session the store does not have.
	other := t.TempDir()
	if err = os.MkdirAll(strings.TrimSuffix(opencodeDB(other), "opencode.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(opencodeDB(other), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, reason := opencodeTranscriptState(opencodeDB(other), "ses_a"); s != nil || reason == "" {
		t.Fatalf("unreadable store: %v %q", s, reason)
	}
	if s := ocState(t, home, "ses_none"); s.total != 0 || len(s.tail()) != 0 {
		t.Fatalf("unknown session: %+v", s)
	}
}
