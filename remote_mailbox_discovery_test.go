package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func TestMailboxCollectSourceFailureIsolationAndStatus(t *testing.T) {
	s, o, now := collectFixture(t)
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.jsonl")
	good := filepath.Join(dir, "good.jsonl")
	for _, path := range []string{bad, good} {
		if err := os.WriteFile(path, []byte(collectRow("one", now.Format(time.RFC3339Nano), "private message")), 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := now.Add(-time.Minute)
	if err := os.Chtimes(bad, old, old); err != nil {
		t.Fatal(err)
	}
	if err := o.CollectSave(bad, []byte(`broken state`), s.ID, ""); err != nil {
		t.Fatal(err)
	}
	includeDiscoveredMailboxSources(t, now)
	if err := collectMailboxTick(now, collectPhones); err == nil || strings.Contains(err.Error(), "broken state") {
		t.Fatal("missing or unsafe error", err)
	}
	got := collectSaved(t)
	if len(got) != 1 || got[0].Conversation != "claude:good" {
		t.Fatal("failed source blocked later source", got)
	}
	var out bytes.Buffer
	if err := printMailboxCollectStatus(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1 sources need retry") || strings.Contains(out.String(), "private message") {
		t.Fatal("missing or unsafe status", out.String())
	}
	if err := o.CollectSave(bad, nil, s.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := collectMailboxTick(now.Add(time.Minute), collectPhones); err != nil {
		t.Fatal(err)
	}
	if n, err := o.CollectErrors(); err != nil || n != 0 {
		t.Fatal("retry did not clear marker", n, err)
	}
}

func TestMailboxCollectStatusDoesNotCreateStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	if err := printMailboxCollectStatus(&out); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatal(out.String())
	}
	if _, err := os.Stat(relayDir()); !os.IsNotExist(err) {
		t.Fatal("status created store", err)
	}
}

func TestMailboxCollectCodexDiscoveryLongMetaAndSubagents(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now()
	dir := filepath.Join(os.Getenv("HOME"), ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]any{"main": "cli", "agent": map[string]any{"subagent": "spawn"}} {
		meta, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": name, "source": source, "padding": strings.Repeat("x", 128*1024)}})
		path := filepath.Join(dir, "rollout-"+name+".jsonl")
		if err := os.WriteFile(path, append(meta, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Malformed old history is filtered before metadata is opened or cached.
	oldPath := filepath.Join(dir, "rollout-old.jsonl")
	if err := os.WriteFile(oldPath, []byte("not metadata"), 0600); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		sources := discoverMailboxSources(now)
		if len(sources) != 1 || sources[0].ID != "codex:main" {
			t.Fatal("long metadata discovery or subagent exclusion", sources)
		}
	}
	mailboxDiscovery.Lock()
	_, cachedOld := mailboxDiscovery.files[oldPath]
	mailboxDiscovery.Unlock()
	if cachedOld {
		t.Fatal("old rollout probed")
	}
	// An unchanged completed source can be skipped without reopening the file.
	path := filepath.Join(dir, "rollout-main.jsonl")
	info, _ := os.Stat(path)
	if id := mailboxCodexID(path, info); id != "main" {
		t.Fatal(id)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if id := mailboxCodexID(path, info); id != "main" {
		t.Fatal("metadata cache missed", id)
	}
}

func TestMailboxCollectUnchangedSourceSkipsHead(t *testing.T) {
	s, o, now := collectFixture(t)
	collectWrite(t, s.Path, collectRow("one", now.Format(time.RFC3339Nano), "one"), false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	// Remove read permissions. Stat remains possible; collection requires no open.
	if err := os.Chmod(s.Path, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(s.Path, 0600)
	if used := collectRun(t, o, s, now, mailboxCollectBudget); used != 0 {
		t.Fatal("unchanged source reread", used)
	}
}

// Keep the mailbox capability as the authority even after errors were recorded.
func TestMailboxCollectDisabledPreservesFailureState(t *testing.T) {
	_, o, now := collectFixture(t)
	if err := o.CollectAttempt("source", now, true); err != nil {
		t.Fatal(err)
	}
	if err := collectMailboxTick(now, []mailbox.Recipient{{Route: "old", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if n, err := o.CollectErrors(); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestMailboxCollectOversizedSourceDoesNotBlockOthers(t *testing.T) {
	_, _, now := collectFixture(t)
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.jsonl")
	f, err := os.OpenFile(bad, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	block := []byte(strings.Repeat("x", 1024*1024))
	for i := 0; i < 21; i++ {
		if _, err := f.Write(block); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-time.Minute)
	if err := os.Chtimes(bad, old, old); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(dir, "good.jsonl")
	if err := os.WriteFile(good, []byte(collectRow("good", now.Format(time.RFC3339Nano), "saved")), 0600); err != nil {
		t.Fatal(err)
	}
	includeDiscoveredMailboxSources(t, now)
	if err := collectMailboxTick(now, collectPhones); err != nil {
		t.Fatal(err)
	}
	// This tick uses its budget; the next continues skipping and reaches
	// the healthy source without rereading the oversized prefix.
	if got := collectSaved(t); len(got) != 0 {
		t.Fatal("read exceeded tick budget")
	}
	if err := collectMailboxTick(now.Add(watcherTick), collectPhones); err != nil {
		t.Fatal(err)
	}
	got := collectSaved(t)
	if len(got) != 1 || got[0].ID != "good" {
		t.Fatal("oversized source blocked later session", got)
	}
}
