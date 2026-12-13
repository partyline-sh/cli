package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func mailboxNativeID(s mailboxSource, line []byte) string {
	var event struct {
		UUID    string `json:"uuid"`
		Payload struct {
			ID string `json:"id"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(line, &event)
	if s.Engine == "codex" {
		return event.Payload.ID
	}
	if s.Engine == "chat" {
		return "chat"
	}
	return event.UUID
}

func mailboxCollectMessages(s mailboxSource, line []byte, offset int64, now time.Time) ([]mailbox.Message, error) {
	var event struct {
		Timestamp string `json:"timestamp"`
	}
	if s.Engine == "chat" {
		var c chatMessage
		if json.Unmarshal(line, &c) != nil || c.Note {
			return nil, nil
		}
		title, origin := "", chatOrigin(c)
		if c.ReactionTo > 0 {
			// It names the sender of the message it reacts to, so it goes where that message goes.
			title, origin = fmt.Sprintf("Reaction to #%d", c.ReactionTo), chatReactionOrigin(c.ReactionTo)
		}
		return []mailbox.Message{{Origin: origin, Title: title, Alert: c.From != "you" && (containsStr(c.To, "you") || mailboxMentionsPerson(c.Text)) && pushAlertOn(alertMention), V: 1, Conversation: "chat", ID: fmt.Sprint(c.Seq), Rev: 1, At: c.At.UTC().Format(time.RFC3339Nano), Kind: "chat", Text: mailboxCut(c.Text, 1<<20, int64(len(c.Text)))}}, nil
	}
	if json.Unmarshal(line, &event) != nil {
		return nil, nil
	}
	entries, _, err := parseTranscriptWith(bytes.NewReader(append(bytes.Clone(line), '\n')), s.Engine, nil, transcriptParse{limit: 1, fullText: true})
	if err != nil {
		return nil, err
	}
	// Tool-only questions have no transcript text. Queue a generic agent event
	// so the alert still depends on this row being accepted by the mailbox.
	// The row is queued whichever kinds are on; the setting decides only the alert.
	alertKind := mailboxAgentEvent(s.Engine, line)
	alert := alertKind != "" && pushAlertOn(alertKind)
	if len(entries) == 0 && alertKind != "" {
		entries = append(entries, transcriptEntry{Role: "assistant", Text: "Agent needs your attention."})
	}
	var out []mailbox.Message
	for _, e := range entries {
		id := mailboxNativeID(s, line)
		if id == "" {
			id = fmt.Sprintf("%s:%d:%s", s.ID, offset, mailboxDigest([]byte(e.Text)))
		}
		kind := "user"
		if e.Role == "assistant" {
			kind = "agent"
		}
		out = append(out, mailbox.Message{Alert: kind == "agent" && alert, V: 1, Conversation: s.ID, ID: id, Rev: 1, At: event.Timestamp, Kind: kind, Engine: s.Engine, Text: mailboxCut(e.Text, 1<<20, int64(len(e.Text)))})
	}
	return out, nil
}

// mailboxLineDir is the working folder a transcript line records, or "": Claude writes it on
// every line, Codex in its session and turn headers. It becomes the origin of what follows.
func mailboxLineDir(line []byte) string {
	var event struct {
		Cwd     string `json:"cwd"`
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	_ = json.Unmarshal(line, &event)
	if event.Cwd != "" {
		return event.Cwd
	}
	return event.Payload.Cwd
}

// These are separate harness rows, rather than a person's XML-bearing prompt.
func mailboxCodexMeta(text string) bool {
	text = strings.TrimSpace(text)
	return strings.HasPrefix(text, "<user_instructions>") || strings.HasPrefix(text, "<environment_context>") || strings.HasPrefix(text, "# AGENTS.md instructions") || strings.HasPrefix(text, "<permissions instructions>")
}
