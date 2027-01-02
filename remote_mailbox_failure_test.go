package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMailboxCollectMetadataFailureIsVisibleAndRetried(t *testing.T) {
	_, o, now := collectFixture(t)
	dir := filepath.Join(os.Getenv("HOME"), ".codex", "sessions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-broken.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session_meta"`), 0600); err != nil {
		t.Fatal(err)
	}
	includeDiscoveredMailboxSources(t, now)
	if err := collectMailboxTick(now, collectPhones); err == nil {
		t.Fatal("discovery failure hidden")
	}
	if n, err := o.CollectErrors(); err != nil || n != 1 {
		t.Fatal("discovery failure not shown", n, err)
	}
	collectWrite(t, path, `{"type":"session_meta","payload":{"id":"fixed","source":"cli"}}`+"\n", false)
	if err := collectMailboxTick(now.Add(time.Minute), collectPhones); err != nil {
		t.Fatal(err)
	}
	if n, err := o.CollectErrors(); err != nil || n != 0 {
		t.Fatal("discovery failure not cleared", n, err)
	}
}
