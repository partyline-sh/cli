package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The fixtures are invented. They carry the columns the reader asks for, with the names
// opencode 1 (session, message, part) and opencode 2 (session_v2, session_message,
// session_part) use.
var (
	ocSchemaV1 = []string{
		`CREATE TABLE session (id text PRIMARY KEY, parent_id text, directory text NOT NULL, title text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, time_archived integer)`,
		`CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
		`CREATE TABLE part (id text PRIMARY KEY, message_id text NOT NULL, session_id text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
	}
	ocSchemaV2 = []string{
		`CREATE TABLE session_v2 (id text PRIMARY KEY, parent_id text, directory text NOT NULL, title text, time_created integer NOT NULL, time_updated integer NOT NULL, time_archived integer)`,
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`,
		`CREATE TABLE session_part (message_id text NOT NULL, session_id text NOT NULL, ordinal integer NOT NULL, type text NOT NULL, call_id text, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL, PRIMARY KEY (message_id, ordinal))`,
	}
)

func ocData(v any) string {
	b, _ := json.Marshal(v)
	return sqlText(string(b))
}

// ocMessage is a session_message row; ocPartRow one of its session_part rows.
func ocMessage(session, id, kind string, seq int, data map[string]any) string {
	return fmt.Sprintf(`INSERT INTO session_message VALUES ('%s', '%s', '%s', %d, %d, %d, %s)`, id, session, kind, seq, 1000+seq, 1000+seq, ocData(data))
}

func ocPartRow(session, message string, ordinal int, kind string, data map[string]any) string {
	return fmt.Sprintf(`INSERT INTO session_part VALUES ('%s', '%s', %d, '%s', NULL, 1, 1, %s)`, message, session, ordinal, kind, ocData(data))
}

func ocTool(name, status string, input map[string]any) map[string]any {
	return map[string]any{"type": "tool", "id": "call", "name": name, "state": map[string]any{"status": status, "input": input, "content": []any{map[string]any{"type": "text", "text": "tool output that never leaves the store"}}}}
}

// ocOldMessage is an opencode 1 message with its parts.
func ocOldMessage(session, id, role string, at int, parts ...map[string]any) []string {
	out := []string{fmt.Sprintf(`INSERT INTO message VALUES ('%s', '%s', %d, %d, %s)`, id, session, at, at, ocData(map[string]any{"role": role}))}
	for i, p := range parts {
		out = append(out, fmt.Sprintf(`INSERT INTO part VALUES ('%s_p%d', '%s', '%s', %d, %d, %s)`, id, i, id, session, at+i, at+i, ocData(p)))
	}
	return out
}

func ocState(t *testing.T, home, session string) *transcriptState {
	t.Helper()
	s, reason := opencodeTranscriptState(opencodeDB(home), session)
	if s == nil {
		t.Fatalf("no conversation: %s", reason)
	}
	return s
}

func ocTexts(entries []transcriptEntry) string {
	var out []string
	for _, e := range entries {
		text := e.Role + ":" + e.Text
		for _, tool := range e.Tools {
			text += fmt.Sprintf("[%s %s %s]", tool.Name, tool.Target, tool.Status)
		}
		out = append(out, text)
	}
	return strings.Join(out, "|")
}

func TestOpencodeTranscriptReadsVersionTwo(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	stmts := append([]string{}, ocSchemaV2...)
	stmts = append(stmts,
		ocMessage("ses_a", "msg_1", "system", 1, map[string]any{"text": "instructions for the model"}),
		ocMessage("ses_a", "msg_2", "user", 2, map[string]any{"text": "add a jobs page", "files": []any{}, "agents": []any{}}),
		ocMessage("ses_a", "msg_3", "synthetic", 3, map[string]any{"text": "a file opencode attached", "description": "context"}),
		ocMessage("ses_a", "msg_4", "assistant", 4, map[string]any{"agent": "build", "model": map[string]any{"id": "secure-large", "providerID": "acme"}, "content": []any{}, "finish": "tool-calls"}),
		ocPartRow("ses_a", "msg_4", 0, "reasoning", map[string]any{"type": "reasoning", "text": "private thinking"}),
		ocPartRow("ses_a", "msg_4", 1, "text", map[string]any{"type": "text", "text": "I will look first."}),
		ocPartRow("ses_a", "msg_4", 2, "tool", ocTool("shell", "completed", map[string]any{"command": "ls jobs", "timeout": 5})),
		ocPartRow("ses_a", "msg_4", 3, "tool", ocTool("write", "error", map[string]any{"content": "package jobs", "path": "/repo/jobs.go"})),
		ocPartRow("ses_a", "msg_4", 4, "tool", ocTool("grep", "running", map[string]any{"pattern": "jobs", "limit": 10})),
		ocMessage("ses_a", "msg_5", "assistant", 5, map[string]any{"content": []any{}, "finish": "stop"}),
		ocPartRow("ses_a", "msg_5", 0, "reasoning", map[string]any{"type": "reasoning", "text": "only thinking so far"}),
		ocMessage("ses_a", "msg_6", "idle", 6, map[string]any{"outcome": "done"}),
		ocMessage("ses_a", "msg_7", "compaction", 7, map[string]any{"summary": "a summary for the model"}),
		ocMessage("ses_a", "msg_8", "model-switched", 8, map[string]any{"model": map[string]any{"id": "secure-small"}}),
		ocMessage("ses_a", "msg_9", "assistant", 9, map[string]any{"content": []any{}, "finish": "stop"}),
		ocPartRow("ses_a", "msg_9", 0, "text", map[string]any{"type": "text", "text": "Done."}),
		ocMessage("ses_other", "msg_x", "user", 1, map[string]any{"text": "another conversation"}),
	)
	sqliteFixture(t, opencodeDB(home), stmts...)
	s := ocState(t, home, "ses_a")
	want := "user:add a jobs page|assistant:I will look first.[shell ls jobs ok][write /repo/jobs.go error][grep jobs running]|assistant:Done."
	if got := ocTexts(s.entries); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if b, _ := json.Marshal(s.tail()); strings.Contains(string(b), "thinking") || strings.Contains(string(b), "never leaves") {
		t.Fatalf("reasoning or tool output was sent: %s", b)
	}
}

func TestOpencodeTranscriptReadsVersionOne(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	stmts := append([]string{}, ocSchemaV1...)
	// Inserted newest first: the order is the creation time, not the order of the rows.
	stmts = append(stmts, ocOldMessage("ses_old", "msg_b", "assistant", 2000,
		map[string]any{"type": "step-start"},
		map[string]any{"type": "text", "text": "Reading it now."},
		map[string]any{"type": "tool", "callID": "c1", "tool": "read", "state": map[string]any{"status": "completed", "input": map[string]any{"filePath": "/repo/parser.go"}, "output": "file contents"}},
		map[string]any{"type": "step-finish", "reason": "stop"})...)
	stmts = append(stmts, ocOldMessage("ses_old", "msg_a", "user", 1000,
		map[string]any{"type": "text", "text": "fix the parser"},
		map[string]any{"type": "text", "text": "contents opencode attached", "synthetic": true})...)
	stmts = append(stmts, ocOldMessage("ses_else", "msg_z", "user", 1500, map[string]any{"type": "text", "text": "another conversation"})...)
	sqliteFixture(t, opencodeDB(home), stmts...)
	want := "user:fix the parser|assistant:Reading it now.[read /repo/parser.go ok]"
	if got := ocTexts(ocState(t, home, "ses_old").entries); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// After an upgrade the old messages are in both generations under the same id.
func TestOpencodeTranscriptUpgradedStoreShowsEachMessageOnce(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	stmts := append(append([]string{}, ocSchemaV1...), ocSchemaV2...)
	stmts = append(stmts, ocOldMessage("ses_up", "msg_1", "user", 1000, map[string]any{"type": "text", "text": "first question"})...)
	stmts = append(stmts, ocOldMessage("ses_up", "msg_2", "assistant", 2000, map[string]any{"type": "text", "text": "first answer"})...)
	stmts = append(stmts, ocOldMessage("ses_up", "msg_0", "user", 500, map[string]any{"type": "text", "text": "never copied"})...)
	stmts = append(stmts,
		ocMessage("ses_up", "msg_1", "user", 1, map[string]any{"text": "first question"}),
		// A copied assistant message keeps its parts in its own content list.
		ocMessage("ses_up", "msg_2", "assistant", 2, map[string]any{"content": []any{
			map[string]any{"type": "text", "text": "first answer"}, ocTool("read", "completed", map[string]any{"path": "/repo/a.go"})}}),
		ocMessage("ses_up", "msg_3", "user", 3, map[string]any{"text": "asked after the upgrade"}),
	)
	sqliteFixture(t, opencodeDB(home), stmts...)
	s := ocState(t, home, "ses_up")
	want := "user:never copied|user:first question|assistant:first answer[read /repo/a.go ok]|user:asked after the upgrade"
	if got := ocTexts(s.entries); got != want || s.total != 4 {
		t.Fatalf("total %d\ngot  %s\nwant %s", s.total, got, want)
	}
}

// A subagent's session has a parent. Its messages are its own session's, never the parent's.
func TestOpencodeTranscriptLeavesOutSubagentSession(t *testing.T) {
	freshTranscriptCache(t)
	home := t.TempDir()
	stmts := append([]string{}, ocSchemaV2...)
	stmts = append(stmts,
		`INSERT INTO session_v2 VALUES ('ses_parent', NULL, '/repo', 'parent', 1, 9, NULL)`,
		`INSERT INTO session_v2 VALUES ('ses_child', 'ses_parent', '/repo', 'subagent', 2, 9, NULL)`,
		ocMessage("ses_parent", "msg_1", "user", 1, map[string]any{"text": "review the change"}),
		ocMessage("ses_parent", "msg_2", "assistant", 2, map[string]any{"content": []any{}}),
		ocPartRow("ses_parent", "msg_2", 0, "tool", ocTool("subagent", "completed", map[string]any{"agent": "explore", "description": "look around", "prompt": "the prompt given to the subagent"})),
		ocMessage("ses_child", "msg_3", "user", 1, map[string]any{"text": "the prompt given to the subagent"}),
		ocMessage("ses_child", "msg_4", "assistant", 2, map[string]any{"content": []any{}}),
		ocPartRow("ses_child", "msg_4", 0, "text", map[string]any{"type": "text", "text": "what the subagent found"}),
	)
	sqliteFixture(t, opencodeDB(home), stmts...)
	if got, want := ocTexts(ocState(t, home, "ses_parent").entries), "user:review the change|assistant:[subagent look around ok]"; got != want {
		t.Fatalf("parent\ngot  %s\nwant %s", got, want)
	}
	if got, want := ocTexts(ocState(t, home, "ses_child").entries), "user:the prompt given to the subagent|assistant:what the subagent found"; got != want {
		t.Fatalf("child\ngot  %s\nwant %s", got, want)
	}
}
