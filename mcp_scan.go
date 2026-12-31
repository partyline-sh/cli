package main

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The MCP servers a session of each engine would be given, read from the engine's own
// configuration files: names and what identifies each server, nothing else is kept from a file
// except a claude server's definition, which a restricted claude session is handed back
// (boundary_mcp_argv.go). Nothing here prints a definition: a definition can carry a token in a
// header, an environment variable or a URL.
//
// Each engine's list is in the engine's own order of precedence, the definition that wins
// first; a name defined twice appears twice, so a copy hidden by another is still seen.

// mcpServer is one server as one file defines it.
type mcpServer struct {
	engine, name string
	from         string   // the file that defines it
	scope        string   // where it is defined, in the engine's words
	command      string   // a server started as a program
	args         []string //
	url          string   // a server reached over the network
	def          []byte   // claude only: the definition as written
	approved     bool     // claude's project scope only: the person approved it in claude
	off          bool     // switched off where it is defined
}

// identity is what makes two definitions the same server under any name: the program and its
// arguments, or the address without its query, fragment and trailing slash (a query can carry
// a token and changes nothing about which server answers), its scheme and host in lower case and
// a default port (443, 80) left out. "" when neither is defined.
func (s mcpServer) identity() string {
	switch {
	case s.command != "":
		return "run:" + strings.Join(append([]string{s.command}, s.args...), "\x00")
	case s.url != "":
		u, err := url.Parse(strings.TrimSpace(s.url))
		if err != nil || u.Host == "" {
			return "url:" + strings.TrimRight(strings.TrimSpace(s.url), "/")
		}
		scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
		if scheme == "https" && port == "443" || scheme == "http" && port == "80" {
			port = "" // the default port, written out
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if port != "" {
			host += ":" + port
		}
		return "url:" + scheme + "://" + host + strings.TrimRight(u.Path, "/")
	}
	return ""
}

// mcpScanners reads each engine's servers for a session started in dir. home is the session's
// account home for the engine, "" for the person's own. A variable so a test can stand in.
var mcpScanners = map[string]func(dir, home string) ([]mcpServer, error){
	"claude":   claudeMCPServers,
	"codex":    codexMCPServers,
	"opencode": func(dir, _ string) ([]mcpServer, error) { return opencodeMCPServers(dir) },
}

// mcpEngines are the engines whose MCP configuration Partyline reads.
var mcpEngines = []string{"claude", "codex", "opencode"}

// mcpNames is each server's name once, in order.
func mcpNames(list []mcpServer) []string {
	var names []string
	for _, s := range list {
		if !slices.Contains(names, s.name) {
			names = append(names, s.name)
		}
	}
	return names
}

// readIfThere is a file's bytes, nil with no error when it does not exist.
func readIfThere(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) || err == nil && len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	return data, err
}

// upToRepo is dir and each folder above it, up to and including the nearest one holding .git;
// every folder above dir when none does.
func upToRepo(dir string) []string {
	chain := ancestors(resolveDir(dir))
	for i, d := range chain {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return chain[:i+1]
		}
	}
	return chain
}
