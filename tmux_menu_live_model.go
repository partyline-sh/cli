package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
)

// The ctrl-\ menu used to print the model recorded in the pane's launch spec. That is the model
// the tab was opened with: a session switched with /model, or resumed by an engine whose default
// changed, went on showing the old name. The model in use is the one on the newest line of the
// session's own history, so the menu reads it from there and keeps the spec only as a fallback.

// modelTail is how far back the history is read for the newest model line. modelTailMax is the
// one retry, for a tail filled by a single oversized tool result.
const (
	modelTail    = 256 << 10
	modelTailMax = 4 << 20
)

// latestTranscriptModel is the model named by the newest line of a claude or codex history that
// carries one, or "" when the file is unreadable or names none in its tail.
func latestTranscriptModel(s aiSession) string {
	if s.storePath == "" || (s.Tool != "claude" && s.Tool != "codex") {
		return ""
	}
	f, err := os.Open(s.storePath)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	for _, span := range []int64{modelTail, modelTailMax} {
		start := fi.Size() - span
		if start < 0 {
			start = 0
		}
		buf := make([]byte, fi.Size()-start)
		if _, err := f.ReadAt(buf, start); err != nil && err != io.EOF {
			return ""
		}
		if start > 0 { // the first line is cut; drop it
			if i := bytes.IndexByte(buf, '\n'); i >= 0 {
				buf = buf[i+1:]
			} else {
				buf = nil
			}
		}
		if model := newestModelLine(buf, s.Tool); model != "" || start == 0 {
			return model
		}
	}
	return ""
}

// newestModelLine walks the lines backwards and returns the first model it finds.
func newestModelLine(buf []byte, tool string) string {
	for len(buf) > 0 {
		line := buf
		if i := bytes.LastIndexByte(bytes.TrimRight(buf, "\n"), '\n'); i >= 0 {
			line, buf = buf[i+1:], buf[:i]
		} else {
			buf = nil
		}
		if !bytes.Contains(line, []byte(`"model"`)) {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Model string `json:"model"`
			} `json:"message"`
			Payload struct {
				Model string `json:"model"`
			} `json:"payload"`
		}
		if json.Unmarshal(bytes.TrimSpace(line), &ev) != nil {
			continue
		}
		model := ev.Payload.Model // codex: turn_context
		if tool == "claude" {
			model = ""
			if ev.Type == "assistant" {
				model = ev.Message.Model
			}
		}
		// Claude Code writes "<synthetic>" on lines it produced itself (an interrupt notice, an
		// API error): no model answered, so it says nothing about which one is selected.
		if model = strings.TrimSpace(model); model != "" && !strings.HasPrefix(model, "<") {
			return model
		}
	}
	return ""
}

// commandEngine names the engine in a pane that has no launch spec, from the pane's foreground
// command, or "" when that command is not an agent's own name (paneEngine in chat_tmux.go reads
// the terminal's process list when that matters; the menu will not pay for a ps per row).
func commandEngine(cmd string) string {
	switch strings.TrimSuffix(strings.ToLower(strings.TrimSpace(cmd)), ".exe") {
	case "claude":
		return "claude"
	case "codex":
		return "codex"
	}
	return ""
}

// menuSession is the history behind a session row, or nil when it cannot be found. byID holds
// every session on this machine. A row launched by partyline is found by its session id; one
// started by hand in a plain tab has no id, so it is matched the way the phone matches it, by the
// agent process and its directory.
func menuSession(it tmuxMenuItem, byID map[string]aiSession, all []aiSession) *aiSession {
	for _, id := range []string{it.nativeID, it.sessKey} {
		if s, ok := byID[id]; ok && id != "" {
			return &s
		}
	}
	if it.nativeID != "" || it.sessKey != "" {
		return nil
	}
	agent, err := paneAgent(it.paneID)
	if err != nil || agent == nil {
		return nil
	}
	return detectedTranscriptSession(agent, it.dir, all)
}

// menuLiveModel is the model a session row is using now, or "" when its history cannot be found.
func menuLiveModel(it tmuxMenuItem, byID map[string]aiSession, all []aiSession) string {
	if s := menuSession(it, byID, all); s != nil {
		return latestTranscriptModel(*s)
	}
	return ""
}
