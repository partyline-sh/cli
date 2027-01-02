package main

import (
	"encoding/json"
	"net/url"
	"strings"
)

// What the index keeps of a tool call besides its name: one named field per tool, never "the
// first argument", which for a tool nobody listed here can be a file's contents.

// searchTargetCap is how much of a tool call's command or path is kept.
const searchTargetCap = 120

// searchTargetFields names, per tool (lower case), the fields its target may come from, first
// one present wins. host marks the tools whose field is an address, of which only the host is kept.
var searchTargetFields = map[string][]string{
	"bash": {"command", "cmd"}, "shell": {"command", "cmd"}, "shell_command": {"command", "cmd"},
	"exec_command": {"command", "cmd"}, "local_shell": {"command", "cmd"},
	"read": {"file_path", "filePath", "path"}, "edit": {"file_path", "filePath", "path"},
	"write": {"file_path", "filePath", "path"}, "multiedit": {"file_path", "filePath", "path"},
	"notebookedit": {"notebook_path"}, "notebookread": {"notebook_path"},
	"grep": {"pattern"}, "glob": {"pattern"}, "list": {"path"}, "ls": {"path"},
	"webfetch": {"url"},
}

// searchToolTarget is the target of one tool call as the index may keep it: the first line of
// the named field, redacted and then cut, or "" for a tool with no named field.
func searchToolTarget(name string, input json.RawMessage) string {
	fields, ok := searchTargetFields[strings.ToLower(name)]
	if !ok {
		return ""
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(input, &args) != nil {
		return ""
	}
	for _, field := range fields {
		var value string
		var words []string
		switch {
		case json.Unmarshal(args[field], &value) == nil:
		case json.Unmarshal(args[field], &words) == nil:
			value = strings.Join(words, " ")
		}
		if value = strings.TrimSpace(value); value == "" {
			continue
		}
		if field == "url" {
			u, err := url.Parse(value)
			if err != nil || u.Host == "" {
				return ""
			}
			return searchCutTarget(u.Hostname())
		}
		value, _, _ = strings.Cut(value, "\n")
		// Redacted whole, then cut: a credential that would straddle the cut is gone before it.
		return searchCutTarget(searchRedact(value))
	}
	return ""
}

func searchCutTarget(s string) string {
	if len(s) <= searchTargetCap {
		return s
	}
	return strings.ToValidUTF8(s[:searchTargetCap], "")
}
