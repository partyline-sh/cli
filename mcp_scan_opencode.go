package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
)

// opencode's MCP servers, from the same files opencodeNamedIn reads (boundary_opencode_scan.go):
// each project file in the start folder and the folders above it, nearest first, then the global
// ones. opencode 1 keeps them as mcp.<name>; opencode 2 as mcp.servers.<name>
// (packages/schema/src/mcp.ts at v2.4.4). A server is {"type":"local","command":[...]} or
// {"type":"remote","url":...}. opencode also gets servers from its plugins, its integrations and
// configuration its organization delivers; none of those is in these files.

func opencodeMCPServers(dir string) ([]mcpServer, error) {
	var files []string
	for _, d := range ancestors(resolveDir(dir)) {
		for _, name := range opencodeProjectFiles {
			files = append(files, filepath.Join(d, name))
		}
	}
	global := opencodeGlobalDir()
	for _, name := range opencodeGlobalFiles {
		files = append(files, filepath.Join(global, name))
	}
	var out []mcpServer
	for _, file := range files {
		data, err := readIfThere(file)
		if err != nil {
			return nil, fmt.Errorf("%s cannot be read (%v)", file, err)
		}
		if data == nil {
			continue
		}
		var doc struct {
			MCP map[string]json.RawMessage `json:"mcp"`
		}
		if err := json.Unmarshal(jsoncToJSON(data), &doc); err != nil {
			return nil, fmt.Errorf("%s cannot be read as JSON with comments (%v). Fix it, or move it aside, and opencode is checked again at its next start", file, err)
		}
		defs := map[string]json.RawMessage{}
		for key, raw := range doc.MCP {
			var nested map[string]json.RawMessage
			if key == "servers" && json.Unmarshal(raw, &nested) == nil && !opencodeServer(raw) {
				for name, def := range nested {
					defs[name] = def
				}
			} else if opencodeServer(raw) {
				defs[key] = raw
			}
		}
		names := make([]string, 0, len(defs))
		for name := range defs {
			names = append(names, name)
		}
		slices.Sort(names)
		scope := "project"
		if filepath.Dir(file) == global {
			scope = "global"
		}
		for _, name := range names {
			var d struct {
				Command  []string `json:"command"`
				URL      string   `json:"url"`
				Enabled  *bool    `json:"enabled"`
				Disabled bool     `json:"disabled"`
			}
			_ = json.Unmarshal(defs[name], &d)
			s := mcpServer{engine: "opencode", name: name, from: file, scope: scope, url: d.URL, approved: true, off: d.Disabled || d.Enabled != nil && !*d.Enabled}
			if len(d.Command) > 0 {
				s.command, s.args = d.Command[0], d.Command[1:]
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// opencodeServer: raw is an object with a "type", which is how a server is written.
func opencodeServer(raw json.RawMessage) bool {
	var d struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(raw, &d) == nil && d.Type != ""
}
