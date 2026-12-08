package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPushAlertRules(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tt := range []struct {
		engine, row string
		want        string
	}{
		{"claude", `{"message":{"role":"assistant","stop_reason":"end_turn"}}`, alertTurn},
		{"claude", `{"message":{"role":"assistant","stop_reason":"tool_use"}}`, ""},
		{"claude", `{"message":{"role":"assistant","content":[{"type":"tool_use","name":"AskUserQuestion"}]}}`, alertQuestion},
		{"claude", `{"message":{"role":"assistant","content":[{"type":"tool_use","name":"mcp__partyline__ask"}]}}`, alertQuestion},
		{"claude", `{"message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash"}]}}`, ""},
		{"claude", `{"message":{"role":"user","stop_reason":"end_turn"}}`, ""},
		{"codex", `{"payload":{"role":"assistant","phase":"final_answer"}}`, alertTurn},
		{"codex", `{"payload":{"role":"assistant","phase":"commentary"}}`, ""},
		{"codex", `{"payload":{"name":"request_user_input"}}`, alertQuestion},
		{"codex", `{"payload":{"role":"user","phase":"final_answer"}}`, ""},
	} {
		if got := mailboxAgentEvent(tt.engine, []byte(tt.row)); got != tt.want {
			t.Errorf("%s: %q", tt.row, got)
		}
	}
	for _, tt := range []struct {
		from, text string
		to         []string
		want       bool
	}{
		{"agent", "@you: ready", nil, true}, {"agent", "ready", []string{"you"}, true},
		{"you", "@you ready", nil, false}, {"agent", "@codex ready", []string{"agent"}, false},
		{"agent", "hello everyone", nil, false},
	} {
		row, _ := json.Marshal(chatMessage{Seq: 1, At: time.Now(), From: tt.from, Text: tt.text, To: tt.to})
		messages, err := mailboxCollectMessages(mailboxSource{Engine: "chat"}, row, 0, time.Now())
		if err != nil || len(messages) != 1 || messages[0].Alert != tt.want {
			t.Fatal(tt, messages, err)
		}
	}
}

func TestPushClaudeRecordedTurnBoundary(t *testing.T) {
	data, err := os.ReadFile("testdata/builder-claude-stream.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(string(data)), "\n")
	if mailboxAgentEvent("claude", []byte(rows[len(rows)-2])) != "" {
		t.Fatal("fixture does not declare end_turn on assistant row")
	}
	if !mailboxTurnFinished("claude", []byte(rows[len(rows)-1])) {
		t.Fatal("recorded boundary missed")
	}
	if !mailboxTurnFinished("claude", []byte(`{"type":"system","subtype":"turn_duration"}`)) {
		t.Fatal("interactive boundary missed")
	}
	if mailboxTurnFinished("claude", []byte(`{"type":"result","subtype":"error","stop_reason":"end_turn"}`)) {
		t.Fatal("failed turn alerted")
	}
}
