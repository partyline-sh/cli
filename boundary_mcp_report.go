package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

// What `ptln boundary add`, `ls` and `check` say about MCP servers. Names only: a server's
// definition can carry a token, and is never printed.

// mcpCredentialNote is the design limit of a claim, said by `edit --mcp` and wherever coverage is.
const mcpCredentialNote = "A boundary withholds a claimed server from sessions outside it, not the server's credentials: a token in ~/.claude.json, ~/.codex/config.toml or an opencode file stays readable by any session that can read that file.\n"

// mcpNotCovered is what the MCP limit does not cover, wherever it is reported.
const mcpNotCovered = mcpCredentialNote + "Not covered for MCP servers: an allowed server is sent whatever the session gives it, and runs as its own process outside the engine's sandbox. " +
	"Servers opencode gets from its plugins, its integrations or configuration its organization delivers are not seen, and engines other than claude, codex and opencode keep theirs outside a boundary. " +
	"Codex configuration delivered by an organization's cloud bundles is not seen; one delivered as macOS managed preferences refuses a codex launch held to a limit. " +
	"Whether --strict-mcp-config holds for MCP servers a Claude agent names is not verified, so a launch held to a limit is refused while an agent file or --agents names one it may not have, or defines one; agents from plugins are not read. " +
	"A server added with `claude mcp add` (or codex's or opencode's own command) from inside a boundary's session goes into your own configuration: boundary sessions do not get it until the boundary allows it, and a session outside gets it unless a boundary claims it.\n"

// mcpVisible is each engine's server names for a session started in dir, Partyline's own left
// out; an engine whose configuration cannot be read is named with why.
func mcpVisible(dir string) (lines []string) {
	for _, engine := range mcpEngines {
		servers, err := mcpScanners[engine](dir, "")
		if err != nil {
			lines = append(lines, fmt.Sprintf("  %-9s cannot be read: %v", engine, err))
			continue
		}
		names := sortedCopy(slices.DeleteFunc(mcpNames(servers), func(n string) bool { return n == partylineMCP }))
		if len(names) > 0 {
			lines = append(lines, fmt.Sprintf("  %-9s %s", engine, strings.Join(names, ", ")))
		}
	}
	return lines
}

// mcpAddReport is `ptln boundary add`'s part: the servers a session in the folder has now, and
// how to allow them. The folder is recorded as told (mcpLegacyNote).
func mcpAddReport(folder boundary, allowed []string, out io.Writer) {
	mcpNoted(mcpNoteKey(folder))
	path := folder.Path
	if len(allowed) > 0 {
		fmt.Fprint(out, mcpCredentialNote)
	}
	lines := mcpVisible(path)
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(out, "MCP servers configured for sessions in this folder:\n%s\nA session here gets %s. Allow one with `ptln boundary edit %s --mcp-add <name>`.\n",
		strings.Join(lines, "\n"), mcpGets(allowed), quoteArg(path))
}

// mcpGets is what a session in a boundary with that list gets.
func mcpGets(list []string) string {
	if len(list) == 0 {
		return "only Partyline's own (" + partylineMCP + ")"
	}
	return "only " + strings.Join(list, ", ") + " and Partyline's own (" + partylineMCP + ")"
}

// mcpInsideText is what `check` says a session in a boundary with that list gets.
func mcpInsideText(list []string) string {
	return "A session in this boundary gets " + mcpGets(list) + ". Claude sessions are started with only those (--strict-mcp-config); codex sessions with every other server, its plugins and its apps switched off. " +
		"opencode is not started while it has a server the boundary does not allow, and no other engine is started here.\n"
}

// mcpCheckReport is `ptln boundary check`'s part for dir, in b (nil for outside every boundary).
func mcpCheckReport(dir string, b *boundary, list []boundary, out io.Writer) {
	if !boundariesDeclared() {
		return
	}
	fmt.Fprint(out, "\nMCP servers:\n")
	if b != nil {
		if note := mcpLegacyNote([]boundary{*b}); note != "" {
			fmt.Fprintln(out, note)
		}
		if b.MCPMode == policyAny {
			fmt.Fprintln(out, "This boundary does not limit or claim MCP servers. Servers claimed by other boundaries, including aliases, are withheld.")
		} else {
			fmt.Fprint(out, mcpInsideText(b.MCP))
		}
	} else {
		var claimed []string
		for _, f := range list {
			if f.MCPMode != policyAny {
				claimed = unionPaths(claimed, f.MCP)
			}
		}
		if len(claimed) == 0 {
			fmt.Fprint(out, "No boundary claims an MCP server, so a session outside every boundary keeps its own.\n")
		} else {
			fmt.Fprintf(out, "Claimed by a boundary: %s. A session outside the boundaries that list one does not get it, nor a copy of it under another name (the same program and arguments, or the same address). "+
				"opencode is not started while it has one.\n", strings.Join(claimed, ", "))
		}
	}
	if lines := mcpVisible(dir); len(lines) > 0 {
		fmt.Fprintf(out, "Configured for sessions in %s:\n%s\n", dir, strings.Join(lines, "\n"))
	}
	fmt.Fprint(out, mcpNotCovered)
}
