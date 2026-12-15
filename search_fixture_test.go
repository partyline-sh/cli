package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Invented conversations for the search tests: no line, path, id or word here comes from a
// real history.

func init() {
	// No test's watcher tick starts a background run; TestSearchWatcherRun calls one itself.
	searchWatchNext.Store(time.Now().Add(24 * time.Hour).UnixNano())
}

type searchFixture struct {
	t    *testing.T
	home string
}

func newSearchFixture(t *testing.T) *searchFixture {
	t.Helper()
	home := realDir(t, t.TempDir(), "home")
	t.Setenv("HOME", home)
	return &searchFixture{t: t, home: home}
}

func searchJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// claude line builders.
func searchClaudeSaid(role, cwd, stamp, text string) string {
	return searchJSON(map[string]any{"type": role, "cwd": cwd, "timestamp": stamp, "message": map[string]any{"role": role, "content": text}})
}

func searchClaudeTool(stamp, id, name string, input map[string]any) string {
	return searchJSON(map[string]any{"type": "assistant", "timestamp": stamp, "message": map[string]any{"role": "assistant",
		"content": []any{map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}}}})
}

func searchClaudeResult(stamp, id, output string) string {
	return searchJSON(map[string]any{"type": "user", "timestamp": stamp, "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": output}}}})
}

func (f *searchFixture) write(path string, lines ...string) string {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *searchFixture) append(path string, lines ...string) {
	f.t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *searchFixture) claudePath(session string) string {
	return filepath.Join(f.home, ".claude", "projects", "-work-proj", session+".jsonl")
}

// claude writes a claude session in folder with the given lines.
func (f *searchFixture) claude(session string, lines ...string) string {
	return f.write(f.claudePath(session), lines...)
}

// codex writes a codex session: its meta line, then the given user and assistant texts in turn.
func (f *searchFixture) codex(id, cwd string, lines ...string) string {
	meta := searchJSON(map[string]any{"type": "session_meta", "timestamp": "2026-03-02T09:00:00Z", "payload": map[string]any{"id": id, "cwd": cwd}})
	return f.write(filepath.Join(f.home, ".codex", "sessions", "2026", "03", "02", "rollout-2026-03-02T09-00-00-"+id+".jsonl"), append([]string{meta}, lines...)...)
}

func searchCodexSaid(role, stamp, text string) string {
	kind := "input_text"
	if role == "assistant" {
		kind = "output_text"
	}
	return searchJSON(map[string]any{"type": "response_item", "timestamp": stamp, "payload": map[string]any{"type": "message", "role": role,
		"content": []any{map[string]any{"type": kind, "text": text}}}})
}

func searchCodexCall(stamp, id, name, arguments, output string) []string {
	return []string{
		searchJSON(map[string]any{"type": "response_item", "timestamp": stamp, "payload": map[string]any{"type": "function_call", "name": name, "arguments": arguments, "call_id": id}}),
		searchJSON(map[string]any{"type": "response_item", "timestamp": stamp, "payload": map[string]any{"type": "function_call_output", "call_id": id, "output": output}}),
	}
}

// run is one run of the index with all the time it wants.
func (f *searchFixture) run() searchCoverage {
	f.t.Helper()
	cov, ran, err := searchRun(time.Minute, true)
	if err != nil || !ran {
		f.t.Fatalf("run: ran=%v err=%v", ran, err)
	}
	return cov
}

// find answers words from the index as `ptln search` would, without bringing it up to date.
func (f *searchFixture) find(words string) []searchHit {
	f.t.Helper()
	return f.query(searchQuery{Words: words, Limit: 50})
}

func (f *searchFixture) query(q searchQuery) []searchHit {
	f.t.Helper()
	db, err := searchOpenRead()
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	shown, err := searchShown(db)
	if err != nil {
		f.t.Fatal(err)
	}
	hits, err := searchSessions(f.t.Context(), db, q, shown)
	if err != nil {
		f.t.Fatalf("%q: %v", q.Words, err)
	}
	return hits
}

func searchSessionsOf(hits []searchHit) string {
	var out []string
	for _, h := range hits {
		out = append(out, h.Engine+":"+h.Session)
	}
	return strings.Join(out, " ")
}

// rows is every indexed row as "role: text", in the order it was read.
func (f *searchFixture) rows() []string {
	f.t.Helper()
	db, err := searchOpenRead()
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT m.id, m.role, m.text FROM messages m ORDER BY m.id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id int64
		var role, text string
		if err := rows.Scan(&id, &role, &text); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%d %s: %s", id, role, text))
	}
	return out
}

// onDisk is every byte the index keeps on disk, as a run left it: the database, its
// write-ahead log, and a set-aside copy. It folds nothing in itself, so what a run left in the
// log is seen.
func (f *searchFixture) onDisk() string {
	f.t.Helper()
	var all strings.Builder
	entries, _ := os.ReadDir(searchDir())
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(searchDir(), e.Name()))
		all.Write(b)
	}
	return all.String()
}

// written is the size and time of the index's file, and how much is in its write-ahead log.
func (f *searchFixture) written() string {
	f.t.Helper()
	info, err := os.Stat(searchIndexPath())
	if err != nil {
		f.t.Fatal(err)
	}
	var log int64
	if wal, err := os.Stat(searchIndexPath() + "-wal"); err == nil {
		log = wal.Size()
	}
	return fmt.Sprintf("%d %d, %d in the log", info.Size(), info.ModTime().UnixNano(), log)
}

// asks counts the membership answers that were not served from the kept ones.
func (f *searchFixture) asks() *int {
	f.t.Helper()
	n, prev := new(int), searchAsk
	searchAsk = func(dir string) (*boundary, error) { *n++; return prev(dir) }
	f.t.Cleanup(func() { searchAsk = prev })
	return n
}
