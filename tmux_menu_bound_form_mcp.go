package main

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// The boundary form's MCP servers (boundary_mcp.go): Partyline's own, always on, then a tick for
// each server a session in the boundary's first folder would be given by claude, codex or opencode,
// and for each the boundary already lists. Save gives the list whole (--mcp); a server the
// boundary listed and the form unticks says "was on". The servers are read in a command, never
// while painting or on a key.

// mcpOffer is a server the form offers, and where it is defined.
type mcpOffer struct{ name, from string }

// boundMCPOffers is what the engines' configuration offers, read off the paint path.
type boundMCPOffers struct{ offers []mcpOffer }

func (boundMCPOffers) boundMsg() {}

// mcpOffersIn is the servers a session started in dir would be given, Partyline's own left out:
// each name once, with the file and the kind of the definition that wins.
func mcpOffersIn(dir string) []mcpOffer {
	var out []mcpOffer
	for _, engine := range mcpEngines {
		servers, err := mcpScanners[engine](dir, "")
		if err != nil {
			continue
		}
		for _, s := range servers {
			if s.name == partylineMCP || isPartylineOwn(s) || slices.ContainsFunc(out, func(o mcpOffer) bool { return o.name == s.name }) {
				continue
			}
			kind := "http"
			if s.command != "" {
				kind = "stdio"
			}
			out = append(out, mcpOffer{name: s.name, from: tildeHome(s.from) + " · " + kind})
		}
	}
	return out
}

// askMCP reads the servers for g's first folder (the home folder for a new boundary).
func (m menuModel) askMCP(g *boundaryGroup) tea.Cmd {
	read := m.act.bound.mcpOffers
	if read == nil {
		return nil
	}
	dir := ""
	if g != nil && len(g.Folders) > 0 {
		dir = g.Folders[0].Path
	}
	return func() tea.Msg { return boundMCPOffers{offers: read(dir)} }
}

// boundFormMCPRows is Partyline's own server, then every server offered or listed.
func boundFormMCPRows(f boundForm) []boundFormRow {
	rows := []boundFormRow{{kind: "mcpown", value: partylineMCP}}
	seen := map[string]bool{}
	add := func(name, from string) {
		if !seen[name] && name != partylineMCP {
			seen[name] = true
			rows = append(rows, boundFormRow{kind: "mcp", value: name, from: from})
		}
	}
	for _, o := range f.mcpOffers {
		add(o.name, o.from)
	}
	for _, name := range f.mcp {
		add(name, "")
	}
	if f.edit != nil {
		for _, name := range f.edit.MCP {
			add(name, "")
		}
	}
	return rows
}

// toggleMCP ticks or unticks a server.
func (f *boundForm) toggleMCP(name string) {
	f.mcpMode = policyList
	if i := slices.Index(f.mcp, name); i >= 0 {
		f.mcp = slices.Delete(f.mcp, i, i+1)
		return
	}
	f.mcp = append(f.mcp, name)
}

// mcpFlag is the list as --mcp takes it.
func mcpFlag(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return policyFlag("", list)
}

// mcpFormLine draws an MCP row.
func mcpFormLine(st gateStyle, f boundForm, r boundFormRow) string {
	if r.kind == "mcpown" {
		return "  " + st.muted("[x] "+menuCell(partylineMCP, 20)+" always on")
	}
	line := "  " + tick(slices.Contains(f.mcp, r.value)) + " " + menuCell(r.value, 20) + " " + st.muted(r.from)
	if f.edit != nil && slices.Contains(f.edit.MCP, r.value) && !slices.Contains(f.mcp, r.value) {
		line += "  " + st.fg(st.th.Warning).Render("was on")
	}
	return line
}
