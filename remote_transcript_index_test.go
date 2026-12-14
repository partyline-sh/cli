package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func transcriptLine(role, text string) string {
	b, _ := json.Marshal(map[string]any{"type": role, "message": map[string]any{"role": role, "content": text}})
	return string(b) + "\n"
}

func appendTranscript(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(strings.Join(lines, "")); err != nil {
		t.Fatal(err)
	}
}

func freshTranscriptCache(t *testing.T) {
	transcriptCache.Lock()
	transcriptCache.files = map[string]*transcriptCursor{}
	transcriptCache.Unlock()
	t.Cleanup(func() {
		transcriptCache.Lock()
		transcriptCache.files = map[string]*transcriptCursor{}
		transcriptCache.Unlock()
	})
}

func indexes(entries []indexedEntry) []int {
	out := []int{}
	for _, e := range entries {
		out = append(out, e.Index)
	}
	return out
}

func TestTranscriptIndexTailDeltaAndPages(t *testing.T) {
	freshTranscriptCache(t)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	var lines []string
	for i := 0; i < 250; i++ {
		lines = append(lines, transcriptLine("user", fmt.Sprintf("turn %d", i)))
	}
	appendTranscript(t, path, lines...)

	s, err := loadTranscriptState(path, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if s.total != 250 || s.dropped != 50 {
		t.Fatalf("total %d dropped %d", s.total, s.dropped)
	}
	var cursor transcriptPeerCursor
	v := s.view(&cursor)
	if v.Mode != "tail" || v.Entries[len(v.Entries)-1].Index != 249 || v.Entries[len(v.Entries)-1].Text != "turn 249" {
		t.Fatalf("tail: %s %v", v.Mode, indexes(v.Entries))
	}
	first := v.Version

	// Nothing changed: an empty delta, byte-identical each time so the channel dedupes it.
	a, _ := json.Marshal(s.view(&cursor))
	b, _ := json.Marshal(s.view(&cursor))
	if string(a) != string(b) || !strings.Contains(string(a), `"mode":"delta","entries":[]`) {
		t.Fatalf("idle views: %s / %s", a, b)
	}

	// New turns arrive as a delta based on the phone's version.
	appendTranscript(t, path, transcriptLine("assistant", "reply 250"), transcriptLine("user", "turn 251"))
	s, _ = loadTranscriptState(path, "claude")
	v = s.view(&cursor)
	if v.Mode != "delta" || *v.BaseVersion != first || fmt.Sprint(indexes(v.Entries)) != "[250 251]" {
		t.Fatalf("delta: %s base %v %v", v.Mode, v.BaseVersion, indexes(v.Entries))
	}

	// Older turns come from recorded offsets, with the same text and indexes as a full read.
	page, err := s.page(10)
	if err != nil || fmt.Sprint(indexes(page)) != "[0 1 2 3 4 5 6 7 8 9]" || page[3].Text != "turn 3" {
		t.Fatalf("old page %v %v", indexes(page), err)
	}
	page, err = s.page(240)
	if err != nil || page[len(page)-1].Index != 239 || page[len(page)-1].Text != "turn 239" || page[0].Index != 176 {
		t.Fatalf("window page %v %v", indexes(page), err)
	}

	// A different epoch (host restart) gets a full tail, never a delta against foreign versions.
	stale := transcriptPeerCursor{Conversation: s.conversation, Epoch: "other", Version: 1}
	if v = s.view(&stale); v.Mode != "tail" {
		t.Fatalf("stale epoch mode %s", v.Mode)
	}
}

func TestTranscriptIndexDeltaCarriesLateToolResult(t *testing.T) {
	freshTranscriptCache(t)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	appendTranscript(t, path,
		transcriptLine("user", "run it"),
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`+"\n",
		transcriptLine("assistant", "waiting"))
	s, _ := loadTranscriptState(path, "claude")
	var cursor transcriptPeerCursor
	s.view(&cursor)

	appendTranscript(t, path, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1"}]}}`+"\n")
	s, _ = loadTranscriptState(path, "claude")
	v := s.view(&cursor)
	if v.Mode != "delta" || fmt.Sprint(indexes(v.Entries)) != "[1]" || v.Entries[0].Tools[0].Status != "ok" {
		t.Fatalf("tool edit delta: %s %+v", v.Mode, v.Entries)
	}
}

func TestTranscriptIndexReplacedFileIsNewConversation(t *testing.T) {
	freshTranscriptCache(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	appendTranscript(t, path, transcriptLine("user", "one"))
	a, _ := loadTranscriptState(path, "claude")
	next := filepath.Join(dir, "next.jsonl")
	appendTranscript(t, next, transcriptLine("user", "other"))
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	b, _ := loadTranscriptState(path, "claude")
	if a.conversation == b.conversation {
		t.Fatalf("replaced file kept identity: %s %s", a.conversation, b.conversation)
	}
	// The same file read again, as after a host restart, keeps its conversation and versions,
	// so a phone's saved cursor still gets a delta.
	freshTranscriptCache(t)
	c, _ := loadTranscriptState(path, "claude")
	if c.conversation != b.conversation || c.epoch != b.epoch || c.version != b.version {
		t.Fatalf("restart identity: %s/%s/%d %s/%s/%d", b.conversation, b.epoch, b.version, c.conversation, c.epoch, c.version)
	}
}

func TestTranscriptIndexRewriteInPlaceIsNewConversation(t *testing.T) {
	freshTranscriptCache(t)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	appendTranscript(t, path, transcriptLine("user", "one"), transcriptLine("assistant", "two"))
	a, _ := loadTranscriptState(path, "claude")
	// Same inode, longer contents: neither a shrink nor a rename.
	if err := os.WriteFile(path, []byte(transcriptLine("user", "a different first turn")+transcriptLine("assistant", "x")+transcriptLine("user", "y")), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := loadTranscriptState(path, "claude")
	if a.conversation == b.conversation || b.total != 3 || b.entries[0].Text != "a different first turn" {
		t.Fatalf("rewrite kept identity or stale rows: %s total %d %q", b.conversation, b.total, b.entries[0].Text)
	}
	// Appends keep it.
	appendTranscript(t, path, transcriptLine("assistant", "z"))
	c, _ := loadTranscriptState(path, "claude")
	if c.conversation != b.conversation || c.epoch != b.epoch || c.total != 4 {
		t.Fatalf("append changed identity")
	}
}

func TestTranscriptIndexPartialFirstLineSettlesLater(t *testing.T) {
	freshTranscriptCache(t)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	line := transcriptLine("user", "first")
	appendTranscript(t, path, line[:10])
	a, _ := loadTranscriptState(path, "claude")
	appendTranscript(t, path, line[10:])
	b, _ := loadTranscriptState(path, "claude")
	freshTranscriptCache(t)
	c, _ := loadTranscriptState(path, "claude")
	if b.total != 1 || b.conversation != c.conversation || a.conversation == b.conversation {
		t.Fatalf("partial head: %s %s %s total %d", a.conversation, b.conversation, c.conversation, b.total)
	}
}

func TestTranscriptSkipsOversizedLine(t *testing.T) {
	freshTranscriptCache(t)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	huge := `{"type":"user","message":{"role":"user","content":"` + strings.Repeat("x", transcriptLineLimit+10) + `"}}` + "\n"
	appendTranscript(t, path, transcriptLine("user", "before"), huge, transcriptLine("assistant", "after"))
	s, err := loadTranscriptState(path, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if s.total != 2 || s.entries[0].Text != "before" || s.entries[1].Text != "after" {
		t.Fatalf("total %d %+v", s.total, s.entries)
	}
	// Offsets still point at the right lines after the skipped one.
	page, err := s.read(1, 2)
	if err != nil || page[0].Text != "after" {
		t.Fatalf("read after skip: %+v %v", page, err)
	}
	// A partial line is left for the next poll, then picked up.
	line := transcriptLine("user", "late")
	appendTranscript(t, path, line[:7])
	if s, _ = loadTranscriptState(path, "claude"); s.total != 2 {
		t.Fatalf("partial counted: %d", s.total)
	}
	appendTranscript(t, path, line[7:])
	if s, _ = loadTranscriptState(path, "claude"); s.total != 3 || s.entries[2].Text != "late" {
		t.Fatalf("partial not resumed: %d", s.total)
	}
}

// A phone that reconnects after the host restarted, holding the cursor from before, gets only
// the turns added since, not the whole tail again.
func TestTranscriptIndexDeltaSurvivesRestart(t *testing.T) {
	freshTranscriptCache(t)
	path := filepath.Join(t.TempDir(), "s.jsonl")
	appendTranscript(t, path, transcriptLine("user", "one"), transcriptLine("assistant", "two"))
	var cursor transcriptPeerCursor
	s, _ := loadTranscriptState(path, "claude")
	if v := s.view(&cursor); v.Mode != "tail" || len(v.Entries) != 2 {
		t.Fatalf("first view: %s %d", v.Mode, len(v.Entries))
	}
	appendTranscript(t, path, transcriptLine("user", "three"))
	freshTranscriptCache(t) // host restart: nothing cached
	s, _ = loadTranscriptState(path, "claude")
	v := s.view(&cursor)
	if v.Mode != "delta" || fmt.Sprint(indexes(v.Entries)) != "[2]" || v.Entries[0].Text != "three" {
		t.Fatalf("after restart: %s %+v", v.Mode, v.Entries)
	}
	// Nothing new: an empty delta, not the tail.
	s, _ = loadTranscriptState(path, "claude")
	if v := s.view(&cursor); v.Mode != "delta" || len(v.Entries) != 0 {
		t.Fatalf("no change: %s %d", v.Mode, len(v.Entries))
	}
}
