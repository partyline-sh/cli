package main

import (
	"strings"
	"testing"
)

func TestClaudeUserTextStripsHarness(t *testing.T) {
	midTurn := "<system-reminder>\nThe user sent a new message while you were working:\nk, check that rule\n\nThis is how Claude Code surfaces messages the user sends mid-turn — within the running turn, often alongside the next tool result, rather than as a separate conversation turn. Address the message above as you continue this turn.\n</system-reminder>"
	for _, tc := range []struct{ in, want string }{
		{midTurn, "k, check that rule"},
		{"real question\n<system-reminder>\nToday's date is 2026-12-01.\n</system-reminder>", "real question"},
		{"<system-reminder>only harness</system-reminder>", ""},
		{"<command-name>/clear</command-name>", ""},
		{"<command-message>review</command-message>\n<command-name>/review</command-name>\n<command-args>PR 12</command-args>", "PR 12"},
		{"<local-command-stdout>ok</local-command-stdout>\nnow fix the tests", "now fix the tests"},
		{"why does `<command-name>` appear in the docs?", "why does `<command-name>` appear in the docs?"},
		{"render <div class=\"x\">hi</div> please", "render <div class=\"x\">hi</div> please"},
		{"plain message", "plain message"},
		{"The user sent a new message while you were working:\nunwrapped\n\nThis is how Claude Code surfaces messages the user sends mid-turn — x", "unwrapped"},
	} {
		if got := claudeUserText(tc.in); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.in[:min(40, len(tc.in))], got, tc.want)
		}
	}
}

func TestClaudeTranscriptDropsHarnessOnlyTurns(t *testing.T) {
	jsonl := `{"type":"user","message":{"role":"user","content":"hello"}}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"<system-reminder>\nnoise\n</system-reminder>"}]}}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"<system-reminder>\nThe user sent a new message while you were working:\nstatus?\n\nThis is how Claude Code surfaces messages the user sends mid-turn — rest.\n</system-reminder>"}]}}
`
	entries, err := readTranscript(strings.NewReader(jsonl), "claude")
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range entries {
		texts = append(texts, e.Text)
	}
	if strings.Join(texts, "|") != "hello|status?" {
		t.Fatalf("entries: %q", texts)
	}
}

func TestClaudeTranscriptDropsSystemSourcedTurns(t *testing.T) {
	notice := `<task-notification>\n<task-id>b1</task-id>\n<status>completed</status>\n</task-notification>`
	jsonl := `{"type":"user","promptSource":"typed","origin":{"kind":"human"},"message":{"role":"user","content":"hello"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}
{"type":"user","promptSource":"system","origin":{"kind":"task-notification"},"message":{"role":"user","content":"` + notice + `"}}
{"type":"user","origin":{"kind":"task-notification"},"message":{"role":"user","content":"` + notice + `"}}
{"type":"user","isMeta":true,"message":{"role":"user","content":"Continue from where you left off."}}
{"type":"user","promptSource":"system","origin":{"kind":"task-notification"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true},{"type":"text","text":"` + notice + `"}]}}
{"type":"user","message":{"role":"user","content":"` + notice + `"}}
{"type":"user","promptSource":"typed","origin":{"kind":"human"},"message":{"role":"user","content":"pasted: ` + notice + `"}}
{"type":"user","message":{"role":"user","content":"what is <task-notification>example</task-notification>?"}}
`
	entries, err := readTranscript(strings.NewReader(jsonl), "claude")
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, e := range entries {
		if e.Role == "user" {
			texts = append(texts, e.Text)
		}
	}
	want := "hello|pasted: <task-notification>\n<task-id>b1</task-id>\n<status>completed</status>\n</task-notification>|what is <task-notification>example</task-notification>?"
	if strings.Join(texts, "|") != want {
		t.Fatalf("user entries: %q", texts)
	}
	if len(entries) < 2 || len(entries[1].Tools) != 1 || entries[1].Tools[0].Status != "error" {
		t.Fatalf("tool result on a system row was not applied: %+v", entries)
	}
}
