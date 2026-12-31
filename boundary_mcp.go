package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Which MCP servers a boundary's sessions may use: its "mcp" list, by the name each engine's
// configuration gives the server. Partyline's own server (the show and ask tools, ask_mcp.go) is
// always allowed and never listed. A boundary with no list allows none besides it, and a file
// written before boundaries covered MCP servers has no list: its boundaries allow none, which is
// said once (mcpLegacyNote).
//
// A server a boundary lists is claimed: sessions outside every boundary that lists it do not get
// it (boundary_mcp_limit.go). How each engine is held to this is boundary_mcp_argv.go.

// partylineMCP is the name Partyline's own server has in every engine's configuration.
const partylineMCP = "partyline"

// mcpNameMax is the longest server name, in bytes.
const mcpNameMax = 100

// checkMCPName refuses what cannot be a server's name in a list given with commas.
func checkMCPName(name string) error {
	if name == "" || len(name) > mcpNameMax || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == ',' }) {
		return fmt.Errorf("%q is not an MCP server name: at most %d bytes, no spaces, commas or control characters", name, mcpNameMax)
	}
	return nil
}

// describeMCP is the list as `ptln boundary ls` prints it.
func describeMCP(list []string) string {
	if len(list) == 0 {
		return "none besides Partyline's own (" + partylineMCP + ")"
	}
	return strings.Join(list, ", ") + ", and Partyline's own (" + partylineMCP + ")"
}

// applyMCP sets the list from --mcp (a whole list, or none), --mcp-add and --mcp-rm.
func (b boundary) applyMCP(flags map[string]string) (boundary, error) {
	set, setting := flags["--mcp"]
	add, adding := flags["--mcp-add"]
	rm, removing := flags["--mcp-rm"]
	if setting && (adding || removing) {
		return b, fmt.Errorf("--mcp gives the whole list; give it alone, or change the list with --mcp-add and --mcp-rm")
	}
	if b.MCPMode == policyAny && (adding || removing) {
		return b, fmt.Errorf("MCP is not limited; set --mcp list:<names> before changing individual servers")
	}
	list := slices.Clone(b.MCP)
	if setting {
		b.MCPMode, list = parsePolicy(set)
		if strings.TrimSpace(set) == "none" {
			list = nil
		}
	}
	list = append(list, splitList(add)...)
	for _, name := range splitList(rm) {
		switch {
		case name == partylineMCP:
			return b, fmt.Errorf("Partyline's own MCP server (%s) is always allowed and cannot be removed", partylineMCP)
		case !slices.Contains(list, name):
			return b, fmt.Errorf("%q is not in the boundary's MCP list (%s)", name, noneOr(b.MCP))
		}
		list = slices.DeleteFunc(list, func(s string) bool { return s == name })
	}
	out := []string{}
	for _, name := range list {
		if name != partylineMCP && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	b.MCP = out
	return b, nil
}

// mcpNotedPath records the folders whose boundary has been said to allow no MCP server.
func mcpNotedPath() string { return filepath.Join(stateDir(), "boundary-mcp-noted.json") }

// mcpLegacyHead begins the note.
const mcpLegacyHead = "MCP servers are now part of a boundary: a session in it gets only the servers the boundary allows, and Partyline's own."

// mcpLegacyNote says, once per folder, that a boundary with no MCP list allows none besides
// Partyline's own, and how to allow one; "" when there is nothing new to say. A boundary made
// by `ptln boundary add` is recorded there and then (mcpNoted), so the note reaches only
// boundaries declared before this, or written into the file by hand.
func mcpLegacyNote(list []boundary) string {
	var told []string
	if b, err := os.ReadFile(mcpNotedPath()); err == nil {
		_ = json.Unmarshal(b, &told)
	}
	var paths, keys []string
	for _, b := range list {
		if key := mcpNoteKey(b); b.MCPMode != policyAny && len(b.MCP) == 0 && !slices.Contains(told, key) && !slices.Contains(keys, key) {
			paths, keys = append(paths, b.Path), append(keys, key)
		}
	}
	if len(paths) == 0 {
		return ""
	}
	mcpNoted(keys...)
	return fmt.Sprintf("%s These allow none besides Partyline's own, and their sessions keep the servers they started with until restarted: %s. "+
		"Allow one with `ptln boundary edit <dir> --mcp-add <name>`.", mcpLegacyHead, strings.Join(paths, ", "))
}

// mcpNoteKey is how a folder is recorded as told: its id, which a moved repository keeps, else
// its path.
func mcpNoteKey(b boundary) string {
	if b.ID != "" {
		return b.ID
	}
	return b.Path
}

// mcpNoted records folders as told, by mcpNoteKey.
func mcpNoted(paths ...string) {
	var told []string
	if b, err := os.ReadFile(mcpNotedPath()); err == nil {
		_ = json.Unmarshal(b, &told)
	}
	if b, err := json.Marshal(unionPaths(told, paths)); err == nil {
		_ = relayPrivateFile(mcpNotedPath(), b)
	}
}

func (b boundary) describeMCP() string {
	if b.MCPMode == policyAny {
		return "not limited (servers claimed by other boundaries withheld)"
	}
	return describeMCP(b.MCP)
}
