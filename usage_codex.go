package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

// Codex history: token_count lines carry total_token_usage, cumulative for the session, so the use
// between two readings is the difference of consecutive totals. A total that goes down means a new
// count started, and the new total is taken whole. The model of a reading is the latest
// turn_context model before it (docs/plans/usage-measurements.md).

// codexTotals is one cumulative reading.
type codexTotals struct {
	Input      int `json:"input_tokens"`
	Cached     int `json:"cached_input_tokens"`      // part of Input
	CacheWrite int `json:"cache_write_input_tokens"` // taken as part of Input, like Cached; zero in every reading measured
	Output     int `json:"output_tokens"`            // reasoning included
	Total      int `json:"total_tokens"`
}

// since is the use between prev and t. Any count lower than before is a new count.
func (t codexTotals) since(prev *codexTotals) codexTotals {
	if prev == nil || t.Total < prev.Total || t.Input < prev.Input || t.Output < prev.Output || t.Cached < prev.Cached || t.CacheWrite < prev.CacheWrite {
		return t
	}
	return codexTotals{Input: t.Input - prev.Input, Cached: t.Cached - prev.Cached, CacheWrite: t.CacheWrite - prev.CacheWrite, Output: t.Output - prev.Output}
}

func (t codexTotals) tokens() usageTokens {
	return usageClasses(engineUsage{In: t.Input, Out: t.Output, Cached: t.Cached}, t.CacheWrite)
}

// codexUsageFiles lists the rollout files under home.
func codexUsageFiles(home string) []string {
	return usageWalk(filepath.Join(home, ".codex", "sessions"), func(rel string) bool {
		return strings.HasPrefix(filepath.Base(rel), "rollout-") && strings.HasSuffix(rel, ".jsonl")
	})
}

type codexUsageReader struct {
	src         *usageSource
	acc         *usageAcc
	placeholder string // the file name, which stands in until the first session header names it
}

func newCodexUsageReader(path string, src *usageSource, acc *usageAcc) *codexUsageReader {
	placeholder := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	if src.Session == "" {
		src.Session = placeholder // until session_meta names it
	}
	return &codexUsageReader{src: src, acc: acc, placeholder: placeholder}
}

var codexUsageMarks = [][]byte{[]byte(`"token_count"`), []byte(`"turn_context"`), []byte(`"session_meta"`)}

func (r *codexUsageReader) line(b []byte) {
	marked := false
	for _, m := range codexUsageMarks {
		marked = marked || bytes.Contains(b, m)
	}
	if !marked {
		return
	}
	var ev struct {
		Timestamp string `json:"timestamp"`
		Type      string `json:"type"`
		Payload   struct {
			Type  string `json:"type"`
			ID    string `json:"id"`
			Cwd   string `json:"cwd"`
			Model string `json:"model"`
			Info  *struct {
				Total *codexTotals `json:"total_token_usage"`
			} `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(b, &ev) != nil {
		return
	}
	p := ev.Payload
	switch {
	case ev.Type == "session_meta":
		// The first header names the file; a subagent's file repeats its parent's header next.
		if r.src.Session != r.placeholder {
			return
		}
		if p.ID != "" {
			r.src.Session = p.ID
		}
		r.src.saw(p.Cwd, time.Time{})
	case ev.Type == "turn_context":
		if p.Model != "" {
			r.src.Model = p.Model
		}
		r.src.saw(p.Cwd, time.Time{})
	case p.Type == "token_count" && p.Info != nil && p.Info.Total != nil:
		at := parseTime(ev.Timestamp)
		if at.IsZero() {
			return
		}
		r.src.saw("", at)
		day, offset := usageDayOf(at)
		use := p.Info.Total.since(r.src.Totals)
		r.src.Totals = p.Info.Total
		r.acc.add(usageKey{Day: day, Offset: offset, Home: r.src.Home, Engine: "codex", Model: r.src.Model, Folder: r.src.Folder, Session: r.src.Session}, use.tokens())
	}
}

func (r *codexUsageReader) finish() {}
