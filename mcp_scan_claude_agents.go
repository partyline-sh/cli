package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Claude subagents can name MCP servers of their own: an "mcpServers" field in an agent file's
// front matter (~/.claude/agents/*.md, .claude/agents/*.md in the folder and the folders above
// it) or in the JSON given with --agents. Whether --strict-mcp-config holds for them has not been
// verified, so a launch held to a limit is refused while one names a server the limit does not
// let it have, or defines one in place (fail closed until verified). Agents from plugins are not
// read.

// claudeAgentServer is one server an agent names: by the name of a configured server, or defined
// in place (inline).
type claudeAgentServer struct {
	file, name string
	inline     bool
}

// claudeAgentServers reads the agent files a claude started in dir would load.
func claudeAgentServers(dir, home string) ([]claudeAgentServer, error) {
	if home == "" {
		home = configHome("claude")
	}
	var files []string
	for _, d := range upToRepo(dir) {
		found, _ := filepath.Glob(filepath.Join(d, ".claude", "agents", "*.md"))
		files = append(files, found...)
	}
	found, _ := filepath.Glob(filepath.Join(home, "agents", "*.md"))
	files = append(files, found...)
	var out []claudeAgentServer
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, fmt.Errorf("the agent file %s cannot be read (%v)", f, err)
		}
		front, ok := frontMatter(data)
		if !ok {
			continue
		}
		var doc struct {
			MCPServers yaml.Node `yaml:"mcpServers"`
		}
		if err := yaml.Unmarshal(front, &doc); err != nil {
			return nil, fmt.Errorf("the front matter of the agent file %s cannot be read as YAML (line %d of it); fix it or move it aside", f, yamlLine(err))
		}
		var v any
		if doc.MCPServers.Kind != 0 {
			_ = doc.MCPServers.Decode(&v)
		}
		out = append(out, agentServersIn(f, v)...)
	}
	return out, nil
}

// typedAgentServers is the servers the JSON given with --agents names.
func typedAgentServers(argv []string) ([]claudeAgentServer, error) {
	var out []claudeAgentServer
	for i := 1; i < optionEnd(argv); i++ {
		value := ""
		switch a := argv[i]; {
		case a == "--agents" && i+1 < len(argv):
			value = argv[i+1]
		case strings.HasPrefix(a, "--agents="):
			value = strings.TrimPrefix(a, "--agents=")
		default:
			continue
		}
		var agents map[string]map[string]any
		if err := json.Unmarshal([]byte(value), &agents); err != nil {
			return nil, fmt.Errorf("its --agents cannot be read as JSON, so whether an agent brings MCP servers of its own is unknown")
		}
		for _, a := range agents {
			out = append(out, agentServersIn("--agents", a["mcpServers"])...)
		}
	}
	return out, nil
}

// agentServersIn is an mcpServers value: names (a list of strings), servers defined in place (a
// map, or a list of maps), or both.
func agentServersIn(file string, v any) []claudeAgentServer {
	var out []claudeAgentServer
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if name, ok := item.(string); ok {
				out = append(out, claudeAgentServer{file: file, name: name})
			} else {
				out = append(out, agentServersIn(file, item)...)
			}
		}
	case map[string]any:
		for name := range x {
			out = append(out, claudeAgentServer{file: file, name: name, inline: true})
		}
	case string:
		out = append(out, claudeAgentServer{file: file, name: x})
	}
	slices.SortFunc(out, func(a, b claudeAgentServer) int { return strings.Compare(a.name, b.name) })
	return out
}

// frontMatter is the YAML between a leading --- line and the next one.
func frontMatter(data []byte) ([]byte, bool) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !bytes.HasPrefix(data, []byte("---\n")) && !bytes.HasPrefix(data, []byte("---\r\n")) {
		return nil, false
	}
	rest := data[bytes.IndexByte(data, '\n')+1:]
	for off := 0; off < len(rest); {
		end := bytes.IndexByte(rest[off:], '\n')
		line := rest[off:]
		if end >= 0 {
			line = rest[off : off+end]
		}
		if strings.TrimRight(string(line), "\r ") == "---" {
			return rest[:off], true
		}
		if end < 0 {
			break
		}
		off += end + 1
	}
	return nil, false
}

func yamlLine(err error) int {
	var line int
	if _, scanErr := fmt.Sscanf(err.Error(), "yaml: line %d:", &line); scanErr == nil {
		return line
	}
	return 0
}

// claudeAgentRefusal is why a claude launch held to l is refused for its agents, "" when it is not.
func claudeAgentRefusal(l mcpLimit, dir, home string, argv []string) (string, error) {
	typed, err := typedAgentServers(argv)
	if err != nil {
		return "", err
	}
	files, err := claudeAgentServers(dir, home)
	if err != nil {
		return "", err
	}
	for _, a := range append(typed, files...) {
		switch {
		case a.inline:
			return fmt.Sprintf("the agent in %s defines an MCP server of its own (%s), and whether --strict-mcp-config holds for an agent's servers has not been verified", a.file, a.name), nil
		case !l.mayUse(a.name):
			return fmt.Sprintf("the agent in %s names the MCP server %s, which this session may not have, and whether --strict-mcp-config holds for an agent's servers has not been verified", a.file, a.name), nil
		}
	}
	return "", nil
}
