package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A spawned Codex subagent's rollout starts with its own header and then repeats its parent's.
// It must be named by the first one, or the parent's conversation looks ambiguous and the phone
// shows nothing for it.
func TestCodexSubagentFileKeepsItsOwnID(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, ".codex", "sessions", "2026", "12", "26")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	parent := "01a16b51-0000-7000-8000-000000000001"
	child := "01a2b57a-0000-7000-8000-000000000002"
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(day, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("rollout-2026-10-23T17-31-16-"+parent+".jsonl",
		`{"type":"session_meta","payload":{"id":"`+parent+`","cwd":"/work","source":"cli"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"build it"}]}}`+"\n")
	write("rollout-2026-12-26T20-10-43-"+child+".jsonl",
		`{"type":"session_meta","payload":{"id":"`+child+`","cwd":"/work","source":{"subagent":{"thread_spawn":{"parent_thread_id":"`+parent+`"}}}}}`+"\n"+
			`{"type":"session_meta","payload":{"id":"`+parent+`","cwd":"/work","source":"cli"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"check connectors"}]}}`+"\n")

	sessions := codexSessions(home)
	ids := map[string]int{}
	for _, s := range sessions {
		ids[s.ID]++
	}
	if ids[parent] != 1 || ids[child] != 1 {
		t.Fatalf("each file must carry its own id once, got %v", ids)
	}
	got := transcriptSession(parent, "codex", sessions)
	if got == nil || filepath.Base(got.storePath) != "rollout-2026-10-23T17-31-16-"+parent+".jsonl" {
		t.Fatalf("the parent's transcript must resolve to its own file, got %+v", got)
	}
}

func TestCodexUsageKeepsFirstSessionHeader(t *testing.T) {
	src := &usageSource{}
	r := newCodexUsageReader("x", src, &usageAcc{})
	r.line([]byte(`{"type":"session_meta","payload":{"id":"child-id","cwd":"/work"}}`))
	r.line([]byte(`{"type":"session_meta","payload":{"id":"parent-id","cwd":"/work"}}`))
	if src.Session != "child-id" {
		t.Fatalf("usage must stay with the file's own session, got %q", src.Session)
	}
}
