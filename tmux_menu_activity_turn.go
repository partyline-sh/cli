package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// What the transcript reader does not keep, read from the same end of the history: the turn's
// output tokens, Claude Code's background commands, and the tool calls codex writes as scripts.

var (
	taskNoticeID     = regexp.MustCompile(`<task-id>([A-Za-z0-9_-]{1,64})</task-id>`)
	taskNoticeStatus = regexp.MustCompile(`<status>([a-z_]{1,24})</status>`)
)

// claudeTurnExtras adds what the transcript reader does not keep: the turn's output tokens (each
// message's last count, a message being written over several lines), and the commands Claude
// Code runs in the background: one starts where a tool result names a backgroundTaskId, and ends
// where Claude Code queues a task notice with a status for that id.
func claudeTurnExtras(buf []byte, start int64, a *sessionActivity) {
	tokens := map[string]int64{}
	commands := map[string]string{} // tool call id → the command it runs in the background
	type task struct {
		id, command string
		at          int64
	}
	var running []task
	historyLines(buf, func(line []byte, at int64) {
		if bytes.Contains(line, []byte(`\u003ctask-notification`)) { // a writer that escapes < and >
			line = bytes.ReplaceAll(bytes.ReplaceAll(line, []byte(`\u003c`), []byte("<")), []byte(`\u003e`), []byte(">"))
		}
		notice := bytes.Contains(line, []byte("<task-notification>"))
		if !notice && !bytes.Contains(line, []byte(`"output_tokens"`)) && !bytes.Contains(line, []byte(`"backgroundTaskId"`)) {
			return
		}
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				ID    string `json:"id"`
				Usage struct {
					Output int64 `json:"output_tokens"`
				} `json:"usage"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			Result json.RawMessage `json:"toolUseResult"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		var blocks []struct {
			Type   string `json:"type"`
			ID     string `json:"id"`
			Name   string `json:"name"`
			ToolID string `json:"tool_use_id"`
			Input  struct {
				Command    string `json:"command"`
				Background bool   `json:"run_in_background"`
			} `json:"input"`
		}
		_ = json.Unmarshal(ev.Message.Content, &blocks)
		switch ev.Type {
		case "assistant":
			if at >= start && ev.Message.ID != "" {
				tokens[ev.Message.ID] = max64(tokens[ev.Message.ID], ev.Message.Usage.Output)
			}
			for _, b := range blocks {
				if b.Type == "tool_use" && b.Name == "Bash" && b.Input.Background {
					commands[b.ID] = b.Input.Command
				}
			}
		case "user", "queue-operation":
			var res struct {
				Task string `json:"backgroundTaskId"`
			}
			if json.Unmarshal(ev.Result, &res) == nil && res.Task != "" {
				t := task{id: res.Task, at: at}
				for _, b := range blocks {
					if b.Type == "tool_result" && commands[b.ToolID] != "" {
						t.command = commands[b.ToolID]
					}
				}
				running = append(running, t)
			}
			if id := taskNoticeID.FindSubmatch(line); notice && id != nil && taskNoticeStatus.Match(line) {
				for i, t := range running {
					if t.id == string(id[1]) {
						running = append(running[:i], running[i+1:]...)
						break
					}
				}
			}
		}
	})
	for _, n := range tokens {
		a.tokens += n
	}
	for _, t := range running {
		a.background = append(a.background, menuSub{kind: "command", desc: activityTargetText("run", t.command), state: "working"})
	}
}

// codexTurnExtras adds the turn's output tokens (token_count lines are cumulative for the session:
// the newest less the last one before the turn) and the tool calls codex writes as scripts
// (custom_tool_call: tools.exec_command({cmd:"…"})), which the transcript reader does not read.
func codexTurnExtras(buf []byte, start int64, a *sessionActivity) {
	var before, newest int64 = -1, -1
	type call struct{ id, name, target string }
	var open []call
	historyLines(buf, func(line []byte, at int64) {
		if !bytes.Contains(line, []byte(`"token_count"`)) && !bytes.Contains(line, []byte(`_tool_call`)) {
			return
		}
		var ev struct {
			Payload struct {
				Type   string `json:"type"`
				Name   string `json:"name"`
				Input  string `json:"input"`
				CallID string `json:"call_id"`
				Info   *struct {
					Total *codexTotals `json:"total_token_usage"`
				} `json:"info"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &ev) != nil {
			return
		}
		p := ev.Payload
		switch {
		case p.Type == "token_count" && p.Info != nil && p.Info.Total != nil:
			if at < start || before < 0 {
				before = int64(p.Info.Total.Output)
			}
			newest = int64(p.Info.Total.Output)
		case at < start:
		case strings.HasSuffix(p.Type, "_tool_call"):
			c := call{id: p.CallID, name: p.Name}
			if m := codexCmd.FindStringSubmatch(p.Input); m != nil {
				c.name = "exec_command"
				if json.Unmarshal([]byte(`"`+m[1]+`"`), &c.target) != nil {
					c.target = m[1]
				}
			} else if m := codexTool.FindStringSubmatch(p.Input); m != nil {
				c.name = m[1]
			}
			a.tools++
			open = append(open, c)
		case strings.HasSuffix(p.Type, "_tool_call_output"):
			for i, c := range open {
				if c.id == p.CallID {
					open = append(open[:i], open[i+1:]...)
					break
				}
			}
		}
	})
	if newest > before && before >= 0 {
		a.tokens = newest - before
	}
	if n := len(open); n > 0 && a.tool == "" {
		a.tool, a.target = open[n-1].name, open[n-1].target
	}
}

// opencodeActivity is the turn from opencode's store, through the reader the phone uses, which
// keeps its own cursor and reads only rows written since. The store gives the tool calls and
// their state; no token count is read from it here.
func opencodeActivity(s aiSession) (sessionActivity, bool) {
	if s.storePath == "" || s.ID == "" {
		return sessionActivity{}, false
	}
	state, _ := opencodeTranscriptState(s.storePath, s.ID)
	if state == nil || len(state.entries) == 0 {
		return sessionActivity{}, false
	}
	a, _ := turnActivity(state.entries)
	a.more = a.more && state.dropped > 0
	return a, true
}
