package main

import (
	"encoding/json"
	"strings"
)

// mailboxAgentEvent is what a transcript row is for alerts: alertQuestion when the agent asks the
// person something, alertTurn when it finished a turn, "" for anything else. Commentary, ordinary
// tool calls and user input still reach the mailbox without waking the phone.
func mailboxAgentEvent(engine string, line []byte) string {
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
		return ""
	}
	if engine == "codex" {
		if mailboxQuestionTool(event.Payload.Name) {
			return alertQuestion
		}
		if event.Payload.Role == "assistant" && event.Payload.Phase == "final_answer" {
			return alertTurn
		}
		return ""
	}
	if engine != "claude" || event.Message.Role != "assistant" {
		return ""
	}
	var blocks []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	_ = json.Unmarshal(event.Message.Content, &blocks)
	for _, b := range blocks {
		if b.Type == "tool_use" && mailboxQuestionTool(b.Name) {
			return alertQuestion
		}
	}
	if event.Message.Stop == "end_turn" || event.Message.Stop == "stop_sequence" {
		return alertTurn
	}
	return ""
}

// mailboxQuestionTool: the tools an agent calls to ask the person and wait. Claude's own, codex's
// own, and partyline's ask tool (ask_mcp.go) under the names each engine gives an MCP tool.
// A permission prompt is not here: it is drawn on the screen and no transcript row records it.
func mailboxQuestionTool(name string) bool {
	switch name {
	case "AskUserQuestion", "request_user_input", "mcp__partyline__ask", "partyline__ask":
		return true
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
