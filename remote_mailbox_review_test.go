package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMailboxCollectTerminatedOversizedRecordAfterMessage(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	first := collectRow("first", at, "first")
	collectWrite(t, s.Path, first+strings.Repeat("x", 9*1024*1024)+"\n"+collectRow("last", at, "last"), false)
	used, err := collectMailboxSource(o, s, collectPhones, now, mailboxCollectBudget)
	if err != nil || used <= 9*1024*1024 || used > mailboxCollectBudget {
		t.Fatal("oversized read not bounded or charged", used, err)
	}
	raw, _ := o.CollectState(s.Path)
	var p mailboxCollectPosition
	if err := json.Unmarshal(raw, &p); err != nil || p.Offset != int64(used) {
		t.Fatal("cursor did not pass oversized record", p.Offset, err)
	}
	got := collectSaved(t)
	if len(got) != 2 || got[0].ID != "first" || got[1].ID != "last" {
		t.Fatal("saved prefix lost")
	}
}

func TestMailboxCollectRemainderIsSoftLimit(t *testing.T) {
	s, o, now := collectFixture(t)
	collectWrite(t, s.Path, collectRow("one", now.Format(time.RFC3339Nano), "message"), false)
	used, err := collectMailboxSource(o, s, collectPhones, now, 32)
	if err != nil || used != 32 {
		t.Fatal("partial tick budget treated as failure", used, err)
	}
	if n, _ := o.Backlog(); n != 0 {
		t.Fatal("incomplete record queued")
	}
	collectRun(t, o, s, now, mailboxCollectBudget)
	if n, _ := o.Backlog(); n != 1 {
		t.Fatal("next tick lost record")
	}
}

func TestMailboxCollectTouchDoesNotRewriteUnreadSource(t *testing.T) {
	s, o, now := collectFixture(t)
	at := now.Format(time.RFC3339Nano)
	first := collectRow("one", at, "first")
	collectWrite(t, s.Path, first+collectRow("two", at, "second"), false)
	collectRun(t, o, s, now, int64(len(first)))
	touched := now.Add(time.Hour)
	if err := os.Chtimes(s.Path, touched, touched); err != nil {
		t.Fatal(err)
	}
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	if len(got) != 2 || got[0].ID != "one" || got[1].ID != "two" {
		t.Fatal("touch caused rescan or false gap")
	}
	f, err := os.Open(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, _ := f.Stat()
	id, _, _ := mailboxSourceIdentity(s.Path, info, f)
	ui, _, _ := transcriptConversation(s.Path, info, f)
	if id == ui {
		t.Fatal("mailbox identity still uses UI parser identity")
	}
}

func TestMailboxCollectMissingTimestampReplayAcrossAppend(t *testing.T) {
	for _, native := range []string{"native", ""} {
		t.Run(native, func(t *testing.T) {
			s, o, now := collectFixture(t)
			collectWrite(t, s.Path, collectRow(native, "", "stable"), false)
			collectRun(t, o, s, now, mailboxCollectBudget)
			// Restore the state saved before Queue: emulate a crash after Queue.
			raw, _ := o.CollectState(s.Path)
			var p mailboxCollectPosition
			if err := json.Unmarshal(raw, &p); err != nil {
				t.Fatal(err)
			}
			p.Offset = 0
			raw, _ = json.Marshal(p)
			if err := o.CollectSave(s.Path, raw, s.ID, ""); err != nil {
				t.Fatal(err)
			}
			collectWrite(t, s.Path, "{}\n", true)
			future := now.Add(time.Hour)
			if err := os.Chtimes(s.Path, future, future); err != nil {
				t.Fatal(err)
			}
			collectRun(t, o, s, future, mailboxCollectBudget)
			got := collectSaved(t)
			if len(got) != 1 || got[0].Rev != 1 || got[0].At != now.Format(time.RFC3339Nano) {
				t.Fatal("replay changed synthetic timestamp")
			}
			collectWrite(t, s.Path, "{}\n"+collectRow(native, "", "stable"), false)
			collectRun(t, o, s, future, mailboxCollectBudget)
			if n, _ := o.Backlog(); n != 1 {
				t.Fatal("rewrite changed fallback fingerprint", n)
			}
		})
	}
}

func TestMailboxCollectFullTextOmitsToolsCutMarker(t *testing.T) {
	s, _, now := collectFixture(t)
	for _, text := range []string{"", "reply"} {
		blocks := []map[string]string{}
		if text != "" {
			blocks = append(blocks, map[string]string{"type": "text", "text": text})
		}
		for i := 0; i < 33; i++ {
			blocks = append(blocks, map[string]string{"type": "tool_use", "name": "shell"})
		}
		row, _ := json.Marshal(map[string]any{"message": map[string]any{"role": "assistant", "content": blocks}})
		got, err := mailboxCollectMessages(s, row, 0, now)
		if err != nil {
			t.Fatal(err)
		}
		if text == "" && len(got) != 0 || text != "" && (len(got) != 1 || got[0].Text != text) {
			t.Fatal("tool marker ingested as message text")
		}
	}
}

func TestMailboxCollectPrunesDeletedAndAgedOutFailures(t *testing.T) {
	_, o, now := collectFixture(t)
	dir := filepath.Join(os.Getenv("HOME"), ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"deleted", "aged"} {
		path := filepath.Join(dir, "rollout-"+name+".jsonl")
		row := `{"type":"session_meta","payload":{"id":"` + name + `","source":"cli"}}` + "\n"
		if err := os.WriteFile(path, []byte(row), 0600); err != nil {
			t.Fatal(err)
		}
		if err := o.CollectAttempt(path, now, true); err != nil {
			t.Fatal(err)
		}
	}
	if len(discoverMailboxSources(now)) != 2 {
		t.Fatal("sources not discovered")
	}
	if err := os.Remove(filepath.Join(dir, "rollout-deleted.jsonl")); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "rollout-aged.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}
	includeDiscoveredMailboxSources(t, now)
	if err := collectMailboxTick(now, collectPhones); err != nil {
		t.Fatal(err)
	}
	if n, err := o.CollectErrors(); err != nil || n != 0 {
		t.Fatal("obsolete failures retained", n, err)
	}
	mailboxDiscovery.Lock()
	defer mailboxDiscovery.Unlock()
	if len(mailboxDiscovery.files) != 0 {
		t.Fatal("obsolete metadata cache entries retained")
	}
}
