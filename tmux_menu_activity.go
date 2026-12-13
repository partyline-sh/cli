package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mattn/go-runewidth"
)

// What a working session's row says it is doing, read from the engine's own history (the session
// file the phone's transcript reads, remote_transcript.go) and never from a model. The words:
//
//	Running: go test ./...   a command in flight, cut to menuActivityTarget cells
//	Reading auth.go          Editing auth.go          Writing auth.go
//	Searching                Browsing the web         Delegating to a subagent
//	Using <tool>             any other tool, by its name
//	Responding…              the newest thing in the turn is the assistant's own text
//	8 tools · 1.2k tok       between tool calls: this turn's tool calls and output tokens
//
// Only a command and a file's name are ever shown: no file contents, no prompt, no search pattern
// and no address. A session in a data boundary says the same states with nothing named
// (Running a command, Editing a file, Using a tool). A session whose history says nothing keeps
// the engine's own word from its screen, as before.

const menuActivityTarget = 48

// sessionActivity is one session's current turn, as its history records it.
type sessionActivity struct {
	tool, target string // the tool call still running, "" when none; target is its command or file
	tools        int    // tool calls in this turn
	more         bool   // the turn began before the part of the history that was read
	tokens       int64  // output tokens in this turn, 0 when the history gives none
	responding   bool   // the newest entry is the assistant's text
	background   []menuSub
}

// activityKind is the vocabulary's word for a tool, and whether its target may be shown: only
// the tools whose target the transcript reader takes from a named argument (a command, a path).
func activityKind(tool string) (kind string, named bool) {
	switch tool {
	case "Bash", "bash", "shell", "shell_command", "exec_command", "local_shell":
		return "run", true
	case "Read", "read":
		return "read", true
	case "Edit", "edit":
		return "edit", true
	case "Write", "write":
		return "write", true
	case "MultiEdit", "NotebookEdit", "apply_patch", "patch", "multiedit":
		return "edit", false
	case "Grep", "Glob", "LS", "grep", "glob", "list", "ToolSearch":
		return "search", false
	case "WebFetch", "WebSearch", "webfetch", "websearch", "web_search":
		return "web", false
	case "Agent", "Task", "task":
		return "agent", false
	}
	return "tool", false
}

// words is the activity as the row says it; generic names nothing (a session in a boundary).
func (a sessionActivity) words(generic bool) string {
	if a.tool != "" {
		kind, named := activityKind(a.tool)
		target := ""
		if named && !generic {
			target = activityTargetText(kind, a.target)
		}
		switch kind {
		case "run":
			if target == "" {
				return "Running a command"
			}
			return "Running: " + target
		case "read", "edit", "write":
			verb := map[string]string{"read": "Reading", "edit": "Editing", "write": "Writing"}[kind]
			if target == "" {
				return verb + " a file"
			}
			return verb + " " + target
		case "search":
			return "Searching"
		case "web":
			return "Browsing the web"
		case "agent":
			return "Delegating to a subagent"
		}
		if name := activityToolName(a.tool); name != "" && !generic {
			return "Using " + name
		}
		return "Using a tool"
	}
	if a.responding && a.tools == 0 {
		return "Responding…"
	}
	var parts []string
	if a.tools > 0 {
		n := fmt.Sprint(a.tools)
		if a.more {
			n += "+"
		}
		if a.tools == 1 && !a.more {
			parts = append(parts, "1 tool")
		} else {
			parts = append(parts, n+" tools")
		}
	}
	if a.tokens > 0 {
		parts = append(parts, activityTokens(a.tokens)+" tok")
	}
	if len(parts) == 0 && a.responding {
		return "Responding…"
	}
	return strings.Join(parts, " · ")
}

// activityTarget is a command on one row, or a file's name without its folders.
func activityTargetText(kind, target string) string {
	target = strings.Join(strings.Fields(termSafe(target)), " ")
	if target == "" {
		return ""
	}
	if kind != "run" {
		target = filepath.Base(target)
	}
	return runewidth.Truncate(target, menuActivityTarget, "…")
}

// activityToolName is a tool's name as the row says it: an MCP tool as "server tool".
func activityToolName(tool string) string {
	tool = strings.TrimPrefix(termSafe(tool), "mcp__")
	tool = strings.Join(strings.Fields(strings.ReplaceAll(tool, "__", " ")), " ")
	return runewidth.Truncate(tool, 28, "…")
}

// activityTokens is a token count in at most four cells: 950, 1.2k, 12k, 1.2M.
func activityTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 10_000:
		return fmt.Sprintf("%dk", n/1_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprint(n)
}

// turnActivity reads a turn off the transcript reader's entries: the entries after the last thing
// the person typed. With no such entry among them the turn began earlier, and the counts are a
// least.
func turnActivity(entries []transcriptEntry) (a sessionActivity, start int64) {
	from := -1
	for i, e := range entries {
		if e.Role == "user" && e.Text != "" {
			from, start = i, e.at
		}
	}
	a.more = from < 0
	for _, e := range entries[from+1:] {
		for _, t := range e.Tools {
			a.tools++
			if t.Status == "running" {
				a.tool, a.target = t.Name, t.Target
			}
		}
		a.responding = len(e.Tools) == 0 && e.Role == "assistant" && e.Text != ""
	}
	return a, start
}
