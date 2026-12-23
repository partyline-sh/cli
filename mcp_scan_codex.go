package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// codex's MCP servers (the mcp_servers table), in its order of precedence: each project's
// .codex/config.toml from the start folder up to its repository (codex reads one only while the
// project is trusted; all are read here, so a server is never missed), the user's config.toml,
// then the system's /etc/codex/config.toml. Measured against codex-rs 0.174.0's source
// (config/src/config_layer_source.rs precedence; codex-mcp/src/mcp/mod.rs). Servers from codex
// plugins and its ChatGPT apps are not in these files: a restricted session is started with
// both switched off (boundary_mcp_argv.go).

// codexSystemFiles are the host-wide files. The managed one outranks every flag Partyline can
// pass (precedence 40, above session flags at 30), so a server it defines cannot be switched off.
var codexSystemConfig, codexManagedConfig = "/etc/codex/config.toml", "/etc/codex/managed_config.toml"

// codexManagedPreferences are where macOS keeps the managed preferences of codex's domain
// (com.openai.codex, codex-rs config/src/loader/macos.rs): a config.toml an organization delivers
// through a device profile, which Partyline cannot read. A variable so a test can point it
// elsewhere. Codex's cloud-delivered configuration bundles leave no file Partyline knows of, and
// its packaged defaults define no MCP server (config/defaults.toml at 0.174.0).
var codexManagedPreferences = func() []string {
	if readBlockOS != "darwin" {
		return nil
	}
	// USER is the login name: macOS keeps a user's managed preferences under it.
	user := strings.TrimSpace(os.Getenv("USER"))
	return []string{"/Library/Managed Preferences/com.openai.codex.plist", filepath.Join("/Library/Managed Preferences", user, "com.openai.codex.plist")}
}

// codexManagedPresent is the managed preferences file that exists, "" for none.
func codexManagedPresent() string {
	for _, f := range codexManagedPreferences() {
		if _, err := os.Stat(f); err == nil {
			return f
		}
	}
	return ""
}

func codexMCPServers(dir, home string) ([]mcpServer, error) {
	if home == "" {
		home = configHome("codex")
	}
	var files []string
	user := filepath.Join(home, "config.toml")
	for _, d := range upToRepo(dir) {
		if f := filepath.Join(d, ".codex", "config.toml"); f != user {
			files = append(files, f)
		}
	}
	files = append(files, user, codexSystemConfig, codexManagedConfig)
	var out []mcpServer
	for _, f := range files {
		scope := "project"
		switch f {
		case user:
			scope = "user"
		case codexSystemConfig:
			scope = "system"
		case codexManagedConfig:
			scope = "managed"
		}
		found, err := codexServersIn(f, scope)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

// codexServersIn reads one config.toml's mcp_servers.
func codexServersIn(path, scope string) ([]mcpServer, error) {
	data, err := readIfThere(path)
	if err != nil {
		return nil, fmt.Errorf("%s cannot be read (%v)", path, err)
	}
	if data == nil {
		return nil, nil
	}
	var doc struct {
		Servers map[string]struct {
			Command string   `toml:"command"`
			Args    []string `toml:"args"`
			URL     string   `toml:"url"`
			Enabled *bool    `toml:"enabled"`
		} `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(string(data), &doc); err != nil {
		// The parser's own message can quote the value it stopped at, which may be a token.
		var parse toml.ParseError
		if errors.As(err, &parse) {
			return nil, fmt.Errorf("%s cannot be read as TOML (line %d)", path, parse.Position.Line)
		}
		return nil, fmt.Errorf("%s: its mcp_servers cannot be read (a value of the wrong type)", path)
	}
	names := make([]string, 0, len(doc.Servers))
	for name := range doc.Servers {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []mcpServer
	for _, name := range names {
		s := doc.Servers[name]
		out = append(out, mcpServer{engine: "codex", name: name, from: path, scope: scope, command: s.Command, args: s.Args, url: s.URL,
			approved: true, off: s.Enabled != nil && !*s.Enabled})
	}
	return out, nil
}
