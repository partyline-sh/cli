package main

import (
	"encoding/json"
	"strings"
)

// Only explicit turn boundaries and question tools qualify. Commentary, ordinary
// tool calls and user input still reach the mailbox without waking the phone.
func mailboxAgentAlert(engine string, line []byte) bool {
	var event struct {
		Message struct {
			Role    string          `json:"role"`
			Stop    string          `json:"stop_reason"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Payload struct {
			Role  string `json:"role"`
			Phase string `json:"phase"`
			Name  string `json:"name"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &event) != nil {
		return false
	}
	if engine == "codex" {
		return event.Payload.Role == "assistant" && event.Payload.Phase == "final_answer" || event.Payload.Name == "request_user_input"
	}
	if engine != "claude" || event.Message.Role != "assistant" {
		return false
	}
	if event.Message.Stop == "end_turn" || event.Message.Stop == "stop_sequence" {
		return true
	}
	var blocks []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	_ = json.Unmarshal(event.Message.Content, &blocks)
	for _, b := range blocks {
		if b.Type == "tool_use" && b.Name == "AskUserQuestion" {
			return true
		}
	}
	return false
}

func mailboxTurnFinished(engine string, line []byte) bool {
	var e struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Stop    string `json:"stop_reason"`
	}
	if engine != "claude" || json.Unmarshal(line, &e) != nil {
		return false
	}
	return e.Type == "system" && e.Subtype == "turn_duration" || e.Type == "result" && e.Subtype == "success" && e.Stop == "end_turn"
}

func mailboxMentionsPerson(text string) bool {
	for _, word := range strings.Fields(text) {
		if chatMentionTag(word) == "you" {
			return true
		}
	}
	return false
}
