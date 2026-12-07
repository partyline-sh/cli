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

// usageRequest is a counted request: what to take back if a later line repeats it. It is named by
// a hash of its id (usage_seen.go).
type usageRequest struct {
	Hash uint64   `json:"h"`
	Key  usageKey `json:"key"`
	usageTokens
}

// usageRecentKept is how many requests a source keeps in full between reads, so that a request
// still being written when one read ended has its last line win in the next.
const usageRecentKept = 8

// claudeUsageFiles lists the session files under home and each session's subagent files:
// <folder>/<session>.jsonl and <folder>/<session>/subagents/<agent>.jsonl.
func claudeUsageFiles(home string) []string {
	return usageWalk(filepath.Join(home, ".claude", "projects"), func(rel string) bool {
		parts := strings.Split(rel, string(filepath.Separator))
		return strings.HasSuffix(rel, ".jsonl") && (len(parts) == 2 || (len(parts) == 4 && parts[2] == "subagents"))
	})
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
	counted  map[uint64]struct{}     // requests counted by earlier reads
	seen     map[uint64]usageRequest // requests of this read, and the last few of the one before
	order    []uint64                // those, oldest first, each once
	fresh    []uint64                // first seen in this read
}

func newClaudeUsageReader(path string, src *usageSource, acc *usageAcc) *claudeUsageReader {
	r := &claudeUsageReader{src: src, acc: acc, seen: map[uint64]usageRequest{}, counted: usageSeenLoad(src)}
	r.session, r.subagent = claudeUsageSession(path)
	for _, q := range src.Recent {
		r.seen[q.Hash] = q
		r.order = append(r.order, q.Hash)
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
	if id == "" {
		r.acc.add(key, tok)
		return
	}
	h := usageRequestHash(id)
	if old, ok := r.seen[h]; ok {
		r.acc.add(old.Key, old.usageTokens.neg()) // the last line seen for a request wins
	} else if _, ok := r.counted[h]; ok {
		return // counted by an earlier read, and no longer among its last few: that count stands
	} else {
		r.order, r.fresh = append(r.order, h), append(r.fresh, h)
	}
	r.acc.add(key, tok)
	r.seen[h] = usageRequest{Hash: h, Key: key, usageTokens: tok}
}

// finish records what the next read needs: the requests counted, and the last few in full.
func (r *claudeUsageReader) finish() {
	usageSeenAppend(r.src, r.fresh)
	r.src.Recent = nil
	for _, h := range r.order[max(0, len(r.order)-usageRecentKept):] {
		r.src.Recent = append(r.src.Recent, r.seen[h])
	}
}
