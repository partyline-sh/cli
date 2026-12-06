package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
)

// Claude history: one JSON object per line. An assistant line carries message.usage and
// message.model; the line itself timestamp, cwd and requestId (docs/plans/usage-measurements.md).
// One request is written on several lines with the same requestId, so a request is counted once
// per file and the last line seen for it wins.

// usageRequest is a counted request: what to take back if a later line repeats its id.
type usageRequest struct {
	ID  string   `json:"id"`
	Key usageKey `json:"key"`
	usageTokens
}

// usageRecentKept is how many requests a source remembers between reads. Within one read every
// request id is remembered; a request repeated across two reads is caught when it is among the
// last few of the earlier one (repeats measured at most three lines apart).
const usageRecentKept = 8

// claudeUsageFiles lists the session files under home and each session's subagent files.
func claudeUsageFiles(home string) []string {
	root := filepath.Join(home, ".claude", "projects")
	files, _ := filepath.Glob(filepath.Join(root, "*", "*.jsonl"))
	subs, _ := filepath.Glob(filepath.Join(root, "*", "*", "subagents", "*.jsonl"))
	return append(files, subs...)
}

// claudeUsageSession is the session a file's tokens belong to and whether the file is a subagent's:
// <folder>/<session>.jsonl, or <folder>/<session>/subagents/agent-<id>.jsonl.
func claudeUsageSession(path string) (session string, subagent bool) {
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "subagents" {
		return filepath.Base(filepath.Dir(dir)), true
	}
	return strings.TrimSuffix(filepath.Base(path), ".jsonl"), false
}

type claudeUsageReader struct {
	src      *usageSource
	acc      *usageAcc
	session  string
	subagent bool
	seen     map[string]usageRequest
	order    []string // request ids, oldest first, each once
}

func newClaudeUsageReader(path string, src *usageSource, acc *usageAcc) *claudeUsageReader {
	r := &claudeUsageReader{src: src, acc: acc, seen: map[string]usageRequest{}}
	r.session, r.subagent = claudeUsageSession(path)
	for _, q := range src.Recent {
		r.seen[q.ID] = q
		r.order = append(r.order, q.ID)
	}
	return r
}

var claudeUsageMark = []byte(`"usage"`)

func (r *claudeUsageReader) line(b []byte) {
	if !bytes.Contains(b, claudeUsageMark) {
		return
	}
	var ev struct {
		Type        string `json:"type"`
		Timestamp   string `json:"timestamp"`
		Cwd         string `json:"cwd"`
		RequestID   string `json:"requestId"`
		UUID        string `json:"uuid"`
		IsSidechain bool   `json:"isSidechain"`
		Message     struct {
			ID    string       `json:"id"`
			Model string       `json:"model"`
			Usage *engineUsage `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(b, &ev) != nil || ev.Type != "assistant" || ev.Message.Usage == nil {
		return
	}
	at := parseTime(ev.Timestamp)
	if at.IsZero() {
		return
	}
	r.src.saw(ev.Cwd, at)
	day, offset := usageDayOf(at)
	key := usageKey{Day: day, Offset: offset, Home: r.src.Home, Engine: "claude", Model: ev.Message.Model, Folder: r.src.Folder, Session: r.session}
	if r.subagent || ev.IsSidechain {
		key.Kind = usageKindSubagent
	}
	id := ev.RequestID
	if id == "" {
		id = ev.Message.ID
	}
	if id == "" {
		id = ev.UUID
	}
	tok := usageClasses(*ev.Message.Usage, ev.Message.Usage.CacheCreate)
	if old, ok := r.seen[id]; ok {
		r.acc.add(old.Key, old.usageTokens.neg())
	} else if id != "" {
		r.order = append(r.order, id)
	}
	r.acc.add(key, tok)
	if id != "" {
		r.seen[id] = usageRequest{ID: id, Key: key, usageTokens: tok}
	}
}

// finish records the last requests for the next read.
func (r *claudeUsageReader) finish() {
	r.src.Recent = nil
	for _, id := range r.order[max(0, len(r.order)-usageRecentKept):] {
		r.src.Recent = append(r.src.Recent, r.seen[id])
	}
}
