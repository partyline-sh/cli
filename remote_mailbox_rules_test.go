package main

import (
	"encoding/json"
	"fmt"
	"os"
	"partyline.sh/partyline/internal/mailbox"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMailboxCollectDisabledAndExcluded(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now()
	for _, phones := range [][]mailbox.Recipient{nil, {{Route: "old", Enabled: true}}, {{Route: "new", Mailbox: true}}} {
		if err := collectMailboxTick(now, phones); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(relayDir()); !os.IsNotExist(err) {
		t.Fatal("disabled collector wrote state", err)
	}
	if err := updateRemoteExclusions(func([]string) []string { return []string{"chat", "claude:session"} }); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.jsonl"), []byte(collectRow("one", now.Format(time.RFC3339Nano), "excluded")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "included.jsonl"), []byte(collectRow("two", now.Format(time.RFC3339Nano), "included")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent-child.jsonl"), []byte(collectRow("child", now.Format(time.RFC3339Nano), "subagent")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "session", "subagents"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session", "subagents", "nested.jsonl"), []byte(collectRow("nested", now.Format(time.RFC3339Nano), "subagent")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := collectMailboxTick(now, collectPhones); err != nil {
		t.Fatal(err)
	}
	got := collectSaved(t)
	if len(got) != 1 || got[0].Conversation != "claude:included" {
		t.Fatal("discovery or exclusion failed", got)
	}
}

func TestMailboxCollectCodexIdentityAndNonMessages(t *testing.T) {
	s, _, now := collectFixture(t)
	s.Engine, s.ID = "codex", "codex:native"
	at := now.Format(time.RFC3339Nano)
	row := fmt.Sprintf(`{"type":"response_item","timestamp":%q,"payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"reply"}]}}`, at)
	first, err := mailboxCollectMessages(s, []byte(row), 42, now)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := mailboxCollectMessages(s, []byte(row), 42, now)
	moved, _ := mailboxCollectMessages(s, []byte(row), 43, now)
	if len(first) != 1 || first[0].ID != again[0].ID || first[0].ID == moved[0].ID {
		t.Fatal("fallback identity")
	}
	for _, line := range []string{`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>injected</environment_context>"}]}}`, `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions\nInjected"}]}}`, `{"type":"response_item","payload":{"type":"function_call","name":"shell"}}`, `{"type":"response_item","payload":{"type":"function_call_output","output":"secret"}}`, `{"type":"event_msg","payload":{"type":"agent_message","message":"duplicate"}}`} {
		got, err := mailboxCollectMessages(s, []byte(line), 0, now)
		if err != nil || len(got) != 0 {
			t.Fatal("nonmessage ingested", err)
		}
	}
}

// Oversized unfinished records advance in bounded chunks without being queued.
func TestMailboxCollectOversizedRecordAdvancesInChunks(t *testing.T) {
	s, o, now := collectFixture(t)
	f, err := os.OpenFile(s.Path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	block := []byte(strings.Repeat("x", 1024*1024))
	for i := 0; i < 21; i++ {
		if _, err = f.Write(block); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	used, err := collectMailboxSource(o, s, collectPhones, now, mailboxCollectBudget)
	if err != nil || used != mailboxCollectBudget {
		t.Fatal("oversized record did not make bounded progress", used, err)
	}
	raw, err := o.CollectState(s.Path)
	var p mailboxCollectPosition
	if err != nil || json.Unmarshal(raw, &p) != nil || p.Offset != mailboxCollectBudget || p.Skip == nil || len(p.Skip.Prefix) != 64*1024 {
		t.Fatal("skip cursor was not persisted", err)
	}
}
