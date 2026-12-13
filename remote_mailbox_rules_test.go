package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"partyline.sh/partyline/internal/mailbox"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMailboxCollectsOnlyIncludedConversations(t *testing.T) {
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
	// Only the conversation that was turned on is collected; the chat room and the other
	// conversation, never chosen, are not.
	chooseRemoteAccess(t, "claude:included")
	collectFromTheStart(t)
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.jsonl"), []byte(collectRow("one", now.Format(time.RFC3339Nano), "never chosen")), 0600); err != nil {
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
		t.Fatal("discovery or inclusion failed", got)
	}
	// Turned off again, nothing new is collected for it; an entry in the old list changes nothing.
	if err := remoteAccess([]string{"off", "claude:included"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "included.jsonl"), []byte(collectRow("two", now.Format(time.RFC3339Nano), "included")+collectRow("three", now.Format(time.RFC3339Nano), "after off")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := collectMailboxTick(now.Add(time.Hour), collectPhones); err != nil {
		t.Fatal(err)
	}
	// What was queued and not yet sealed went with the access, and nothing new was collected.
	if got := collectSaved(t); len(got) != 0 {
		t.Fatal("queued or collected after access was turned off", got)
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

// Turning access on starts collection from that moment: what was written while it was off, and
// what a never-collected conversation already held, is not queued; what is written after is.
func TestMailboxCollectsFromWhenAccessWasTurnedOn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	write := func(conversation, id, text string) {
		t.Helper()
		rows[conversation] += collectRow(id, time.Now().Format(time.RFC3339Nano), text)
		if err := os.WriteFile(filepath.Join(dir, conversation+".jsonl"), []byte(rows[conversation]), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond) // the next event is strictly later
	}
	tick := 0
	texts := func() (got []string) {
		t.Helper()
		tick++
		if err := collectMailboxTick(time.Now().Add(time.Duration(tick)*time.Hour), collectPhones); err != nil {
			t.Fatal(err)
		}
		for _, m := range collectSaved(t) {
			got = append(got, m.Text)
		}
		return got
	}
	write("fresh", "old", "before it was ever on")
	chooseRemoteAccess(t, "claude:fresh", "claude:toggled")
	time.Sleep(5 * time.Millisecond)
	write("fresh", "new", "after first on")
	write("toggled", "one", "while on")
	if got := texts(); !slices.Equal(got, []string{"after first on", "while on"}) && !slices.Equal(got, []string{"while on", "after first on"}) {
		t.Fatal(got)
	}
	if err := remoteAccess([]string{"off", "claude:toggled"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	write("toggled", "m1", "M1 written while off")
	texts()
	chooseRemoteAccess(t, "claude:toggled")
	time.Sleep(5 * time.Millisecond)
	write("toggled", "m2", "M2 written after on")
	got := texts()
	if slices.Contains(got, "M1 written while off") || slices.Contains(got, "before it was ever on") || !slices.Contains(got, "M2 written after on") {
		t.Fatal(got)
	}
}
