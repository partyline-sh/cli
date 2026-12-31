package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// claude's MCP servers, in its order of precedence: local scope (~/.claude.json, under the
// project's folder), project scope (.mcp.json in the folder and the folders above it), user
// scope (~/.claude.json, top level). A project-scope server is used only once the person
// approved it in claude (enableAllProjectMcpServers, enabledMcpjsonServers, never one in
// disabledMcpjsonServers), in ~/.claude.json's entry for the folder or in a settings file.
// Servers from plugins and claude.ai connectors are not in these files.

// claudeConfigFile is the ~/.claude.json of a claude whose configuration folder is home ("" for
// the person's own): outside the folder for the default one, inside it otherwise
// (accountHomeNeedsEnv says which).
func claudeConfigFile(home string) string {
	if home == "" {
		home = configHome("claude")
	}
	if !accountHomeNeedsEnv("claude", home) {
		return filepath.Join(filepath.Dir(home), ".claude.json")
	}
	return filepath.Join(home, ".claude.json")
}

// claudeProject is the part of ~/.claude.json's entry for one folder that says which servers
// it has and uses.
type claudeProject struct {
	MCPServers   map[string]json.RawMessage `json:"mcpServers"`
	Enabled      []string                   `json:"enabledMcpjsonServers"`
	Disabled     []string                   `json:"disabledMcpjsonServers"`
	EnableAll    bool                       `json:"enableAllProjectMcpServers"`
	SwitchedOff  []string                   `json:"disabledMcpServers"`
	hasApprovals bool
}

func claudeMCPServers(dir, home string) ([]mcpServer, error) {
	if home == "" {
		home = configHome("claude")
	}
	file := claudeConfigFile(home)
	data, err := readIfThere(file)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read (%v)", file, err)
	}
	var top struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
		Projects   map[string]claudeProject   `json:"projects"`
	}
	if data != nil {
		if err := json.Unmarshal(data, &top); err != nil {
			return nil, fmt.Errorf("%s cannot be read as JSON (%v)", file, err)
		}
	}
	folders := ancestors(resolveDir(dir))
	if abs, err := filepath.Abs(dir); err == nil && abs != folders[0] {
		folders = append(ancestors(abs), folders...)
	}
	var out []mcpServer
	approval := claudeProject{}
	for _, f := range folders {
		p, ok := top.Projects[f]
		if !ok {
			continue
		}
		out = append(out, claudeDefs(p.MCPServers, file, "local", p.SwitchedOff)...)
		if !approval.hasApprovals { // the folder's own entry, the nearest one
			approval, approval.hasApprovals = p, true
		}
	}
	settings, err := claudeApprovals(home, folders)
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		path := filepath.Join(f, ".mcp.json")
		data, err := readIfThere(path)
		if err != nil {
			return nil, fmt.Errorf("%s cannot be read (%v)", path, err)
		}
		if data == nil {
			continue
		}
		var project struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if err := json.Unmarshal(data, &project); err != nil {
			return nil, fmt.Errorf("%s cannot be read as JSON (%v)", path, err)
		}
		for _, s := range claudeDefs(project.MCPServers, path, "project", approval.SwitchedOff) {
			off := slices.Contains(approval.Disabled, s.name) || slices.Contains(settings.Disabled, s.name)
			s.approved = !off && (approval.EnableAll || settings.EnableAll || slices.Contains(approval.Enabled, s.name) || slices.Contains(settings.Enabled, s.name))
			out = append(out, s)
		}
	}
	return append(out, claudeDefs(top.MCPServers, file, "user", approval.SwitchedOff)...), nil
}

// claudeDefs is one file's servers, by name in a stable order.
func claudeDefs(defs map[string]json.RawMessage, from, scope string, off []string) []mcpServer {
	names := make([]string, 0, len(defs))
	for name := range defs {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []mcpServer
	for _, name := range names {
		var d struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			URL     string   `json:"url"`
		}
		_ = json.Unmarshal(defs[name], &d) // an unusual definition still counts by its name
		out = append(out, mcpServer{engine: "claude", name: name, from: from, scope: scope, command: d.Command, args: d.Args, url: d.URL,
			def: defs[name], approved: scope != "project", off: slices.Contains(off, name)})
	}
	return out
}

// claudeApprovals is what claude's settings files say about project-scope servers: the user's
// settings and each folder's .claude/settings.json and settings.local.json.
func claudeApprovals(home string, folders []string) (claudeProject, error) {
	files := []string{filepath.Join(home, "settings.json")}
	for _, f := range folders {
		files = append(files, filepath.Join(f, ".claude", "settings.json"), filepath.Join(f, ".claude", "settings.local.json"))
	}
	var all claudeProject
	for _, path := range files {
		data, err := readIfThere(path)
		if err != nil {
			return all, fmt.Errorf("%s cannot be read (%v)", path, err)
		}
		if data == nil {
			continue
		}
		var s claudeProject
		if err := json.Unmarshal(data, &s); err != nil {
			return all, fmt.Errorf("%s cannot be read as JSON (%v)", path, err)
		}
		all.EnableAll = all.EnableAll || s.EnableAll
		all.Enabled = append(all.Enabled, s.Enabled...)
		all.Disabled = append(all.Disabled, s.Disabled...)
	}
	return all, nil
}

// claudeManagedMCP is the file through which an organization fixes claude's MCP servers; while
// it exists claude refuses --strict-mcp-config. A variable so a test can point it elsewhere.
var claudeManagedMCP = func() string {
	if readBlockOS == "darwin" {
		return "/Library/Application Support/ClaudeCode/managed-mcp.json"
	}
	return "/etc/claude-code/managed-mcp.json"
}

func claudeManagedMCPPresent() bool {
	_, err := os.Stat(claudeManagedMCP())
	return err == nil
}
