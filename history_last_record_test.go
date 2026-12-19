package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stamped is a Claude record written at a time; stop is the assistant message's stop_reason.
func stamped(kind, stop string, at time.Time) string {
	msg := map[string]any{"role": kind, "content": []any{map[string]any{"type": "text", "text": "synthetic"}}}
	if stop != "" {
		msg["stop_reason"] = stop
	}
	return jsonLine(map[string]any{"type": kind, "timestamp": at.UTC().Format(time.RFC3339Nano), "message": msg})
}

// resumedSubagent writes a subagent the way a resume of its session leaves it: the history ends
// on a record written at last, and both files were rewritten just now (mtime now, a fresh record
// with no finished mark).
func resumedSubagent(t *testing.T, store, id, meta string, last time.Time, lines ...string) {
	t.Helper()
	dir := filepath.Join(strings.TrimSuffix(store, ".jsonl"), "subagents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := strings.Join(append([]string{stamped("user", "", last.Add(-time.Minute))}, lines...), "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "agent-"+id+".jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent-"+id+".meta.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A resume touches every subagent's files. One whose own last record is days old, or that ended
// on its final answer, is not working however fresh its files are; one that wrote a record a
// moment ago is. Whole seconds only: release builds run on a disk with whole-second mtimes.
func TestResumedSubagentsCountFromTheirLastRecord(t *testing.T) {
	s := historyFile(t, "claude", claudeUser("go"))
	now := time.Now()
	old := now.Add(-72 * time.Hour)
	resumedSubagent(t, s.storePath, "old1", `{"description":"Finished days ago","requestShape":"background"}`, old,
		stamped("assistant", "tool_use", old))
	resumedSubagent(t, s.storePath, "old2", `{"description":"Old, unmarked"}`, old, stamped("user", "", old))
	resumedSubagent(t, s.storePath, "done", `{"description":"Gave its answer","requestShape":"background"}`, now.Add(-5*time.Second),
		stamped("assistant", "end_turn", now.Add(-5*time.Second)))
	resumedSubagent(t, s.storePath, "live", `{"description":"Still at it","requestShape":"background"}`, now.Add(-3*time.Second),
		stamped("assistant", "tool_use", now.Add(-3*time.Second)))
	resumedSubagent(t, s.storePath, "live2", `{"description":"Unmarked, at it"}`, now.Add(-2*time.Second),
		stamped("user", "", now.Add(-2*time.Second)))
	var got []string
	for _, sub := range claudeSubagents(s.storePath, now) {
		got = append(got, sub.desc)
	}
	if strings.Join(got, "|") != "Still at it|Unmarked, at it" {
		t.Errorf("working after a resume: %v", got)
	}
}

// The cache follows a change in the file: a finished subagent written to again counts again.
func TestLastRecordReadAgainWhenTheFileChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-x.jsonl")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.WriteFile(path, []byte(stamped("assistant", "end_turn", old)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := historyLastRecord(path); !rec.ok || !rec.final || !rec.at.Equal(old) {
		t.Fatalf("first read: %+v", rec)
	}
	now := time.Now().Truncate(time.Second)
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(stamped("user", "", now) + "\n" + `{"partial":` /* a line still being written */)
	_ = f.Close()
	if rec := historyLastRecord(path); !rec.ok || rec.final || !rec.at.Equal(now) {
		t.Fatalf("after a write: %+v", rec)
	}
	if rec := historyLastRecord(filepath.Join(t.TempDir(), "none")); rec.ok {
		t.Errorf("a missing file: %+v", rec)
	}
}

// A main session's file touched by a resume is not live when its last record is old; one written
// to just now is; a history with no stamped records keeps the mtime rule.
func TestLiveConfirmedByTheLastRecord(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	touched := write("touched.jsonl", stamped("assistant", "end_turn", now.Add(-48*time.Hour))+"\n")
	writing := write("writing.jsonl", stamped("user", "", now.Add(-2*time.Second))+"\n")
	codex := write("rollout.jsonl", jsonLine(map[string]any{"type": "event_msg", "timestamp": now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)})+"\n")
	plain := write("plain.jsonl", "{}\n")
	all := []aiSession{
		{Tool: "claude", ID: "touched", storePath: touched, LastActive: now},
		{Tool: "claude", ID: "writing", storePath: writing, LastActive: now},
		{Tool: "codex", ID: "codex", storePath: codex, LastActive: now},
		{Tool: "claude", ID: "plain", storePath: plain, LastActive: now},
		{Tool: "gemini", ID: "gemini", LastActive: now},
		{Tool: "claude", ID: "stale", storePath: writing, LastActive: now.Add(-time.Hour)},
	}
	markLive(all, now)
	var live []string
	for _, s := range all {
		if s.Live {
			live = append(live, s.ID)
		}
	}
	if strings.Join(live, ",") != "writing,plain,gemini" {
		t.Errorf("live: %v", live)
	}
}
