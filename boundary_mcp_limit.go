package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// Which MCP servers one launch may have. Inside a boundary: the ones its list names (the
// intersection when the session works in several), and Partyline's own. Outside every boundary:
// every server it would have, less each one a boundary claims. A server is claimed by its name,
// and also by what it is (mcpServer.identity: the program and arguments, or the address): a
// server defined under another name with the same program and arguments, or the same address,
// as a claimed one is the same server, and is withheld too. A claimed server's identity is read
// from the configuration each engine has in the boundary's folders.
//
// With no boundary declared nothing here reads a file, and a launch is not changed.

// mcpLimit is what a launch is held to; the zero value changes nothing.
type mcpLimit struct {
	launchDefinitions bool     // launch flags or agents can supply servers absent from scanners
	member            bool     // boundary membership, independent of MCP policy
	claims            []string // outstanding names, including definitions supplied at launch
	claimIDs          []string // outstanding server identities
	inside            bool
	in                []boundary  // inside: the boundaries it works in
	where             string      // inside: their folders, for messages
	allowed           []string    // inside: the names it may use besides Partyline's own
	withheld          []string    // outside: the names of its servers it must not get
	servers           []mcpServer // the engine's servers, as read
}

// tag is the limit as it is recorded on the pane a session runs in, so that a session started
// under another limit is listed as needing a restart (boundary_cover.go).
func (l mcpLimit) tag() string {
	switch {
	case l.inside:
		return "in:" + strings.Join(sortedCopy(l.allowed), ",")
	case l.member && l.launchDefinitions && len(l.claims) > 0:
		return "claims:" + boundaryDeclarationHash([]byte(strings.Join(sortedCopy(l.claims), "\x00")+"\x01"+strings.Join(sortedCopy(l.claimIDs), "\x00"))) + ":out:" + strings.Join(sortedCopy(l.withheld), ",")
	case len(l.withheld) > 0:
		return "out:" + strings.Join(sortedCopy(l.withheld), ",")
	}
	return ""
}

func sortedCopy(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return slices.Compact(out)
}

// mcpLimitFor is the limit for argv, the command sp is about to start with.
func mcpLimitFor(sp Spec, argv []string) (mcpLimit, error) {
	if len(argv) == 0 || plainShell(argv) || !boundariesDeclared() && !hasGeneratedMCPConfig(argv) {
		return mcpLimit{}, nil
	}
	set := loadBoundaries()
	if set.broken != nil {
		return mcpLimit{}, fmt.Errorf("%w, so which MCP servers the boundaries allow and claim is unknown. %s", set.broken, boundaryFixFile)
	}
	ask := sp
	ask.Argv = argv
	dirs, err := launchDirs(ask)
	if err != nil {
		return mcpLimit{}, err
	}
	engine := mcpEngineOf(argv[0])
	var in []*boundary
	for _, d := range dirs {
		b, err := boundaryFor(d)
		if err != nil {
			return mcpLimit{}, err
		}
		if b != nil && !slices.ContainsFunc(in, func(o *boundary) bool { return o.Path == b.Path }) {
			in = append(in, b)
		}
	}
	scan, scanned := mcpScanners[engine]
	if !scanned && len(in) == 0 {
		return mcpLimit{}, nil
	}
	limited := slices.ContainsFunc(in, func(b *boundary) bool { return b.MCPMode != policyAny })
	claims := slices.DeleteFunc(slices.Clone(set.list), func(b boundary) bool {
		return b.MCPMode == policyAny || len(b.MCP) == 0 || slices.ContainsFunc(in, func(own *boundary) bool { return own.Group != "" && own.Group == b.Group || own.Path == b.Path })
	})
	// An unrestricted launch does not depend on configuration being readable.
	if !limited && len(claims) == 0 && !hasGeneratedMCPConfig(argv) {
		return mcpLimit{member: len(in) > 0}, nil
	}
	var servers []mcpServer
	if scanned {
		if servers, err = scan(dirs[0], sp.AccountHome); err != nil {
			return mcpLimit{}, fmt.Errorf("which MCP servers it would have cannot be read: %v", err)
		}
	}
	// A not-limited boundary imposes no list and claims no servers. A launch
	// spanning a list boundary still obeys that list. Otherwise it loses the
	// claims of boundaries it is outside, including aliases by identity.
	l := mcpLimit{servers: servers, member: len(in) > 0, launchDefinitions: hasLaunchMCPDefinitions(argv)}
	if engine == "claude" && !limited && len(claims) > 0 {
		typed, err := typedAgentServers(argv)
		if err != nil {
			return mcpLimit{}, err
		}
		files, err := claudeAgentServers(dirs[0], sp.AccountHome)
		if err != nil {
			return mcpLimit{}, err
		}
		l.launchDefinitions = l.launchDefinitions || len(typed) > 0 || len(files) > 0
	}
	var where []string
	for _, b := range in {
		l.in = append(l.in, *b)
		if b.MCPMode == policyAny {
			continue
		}
		if !l.inside {
			l.allowed = slices.Clone(b.MCP)
		} else {
			l.allowed = slices.DeleteFunc(l.allowed, func(name string) bool { return !slices.Contains(b.MCP, name) })
		}
		l.inside = true
		where = append(where, b.Path)
	}
	if l.inside {
		l.where = strings.Join(where, " and ")
		return l, nil
	}
	names, ids, err := mcpClaims(claims, engine)
	if err != nil {
		return mcpLimit{}, err
	}
	l.claims, l.claimIDs = names, ids
	for _, s := range servers {
		if isPartylineOwn(s) {
			continue
		}
		if (slices.Contains(names, s.name) || s.identity() != "" && slices.Contains(ids, s.identity())) && !slices.Contains(l.withheld, s.name) {
			l.withheld = append(l.withheld, s.name)
		}
	}
	return l, nil
}

// mcpEngineOf is the engine a program is, by the same lookup every launch check uses
// (eng.ForProgram), else the program's own name.
func mcpEngineOf(program string) string {
	program = filepath.Base(program)
	if e, known := eng.ForProgram(program); known {
		return e.Name
	}
	return program
}

// mcpClaims is every name a boundary lists, and the identity of each server of that name in the
// configuration each engine has in the boundary's folders. Only the configuration of the engine
// being started (launching) refuses when it cannot be read: another engine's file that cannot be
// read is passed over, so a copy defined in it is not told apart, and that engine's own launches
// are refused where its file is read for them.
func mcpClaims(list []boundary, launching string) (names, ids []string, err error) {
	for _, b := range list {
		if b.MCPMode == policyAny || len(b.MCP) == 0 {
			continue
		}
		names = unionPaths(names, b.MCP)
		for _, engine := range mcpEngines {
			servers, err := mcpScanners[engine](b.Path, "")
			if err != nil && engine != launching {
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("the MCP servers the boundary %s claims cannot be read, so a copy of one under another name could not be told apart: %v", b.Path, err)
			}
			for _, s := range servers {
				if id := s.identity(); id != "" && slices.Contains(b.MCP, s.name) && !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
	}
	return names, ids, nil
}

// effective is the server each name resolves to in the engine (the first definition), less the
// ones switched off where they are defined and claude project servers the person has not approved.
func (l mcpLimit) effective() []mcpServer {
	var out []mcpServer
	var seen []string
	for _, s := range l.servers {
		if slices.Contains(seen, s.name) {
			continue
		}
		seen = append(seen, s.name)
		if !s.off && s.approved {
			out = append(out, s)
		}
	}
	return out
}

// mayUse: the limit lets the session have the server of that name. Partyline's own server is
// not among the servers read from a configuration (it is added to the command in the pane), so a
// configured server named partyline is the person's, and is held to the limit like any other.
func (l mcpLimit) mayUse(name string) bool {
	if l.inside {
		return slices.Contains(l.allowed, name)
	}
	return !slices.Contains(l.withheld, name) && !slices.Contains(l.claims, name)
}

// mayUseServer is mayUse for one definition: Partyline's own server, under any name, is always
// allowed.
func (l mcpLimit) mayUseServer(s mcpServer) bool {
	return isPartylineOwn(s) || l.mayUse(s.name) && (s.identity() == "" || !slices.Contains(l.claimIDs, s.identity()))
}

// isPartylineOwn: s is Partyline's own server by what it runs (a ptln binary's `mcp`), not by
// its name.
func isPartylineOwn(s mcpServer) bool {
	if len(s.args) == 0 || s.args[0] != "mcp" || s.command == "" {
		return false
	}
	base := strings.ToLower(filepath.Base(s.command))
	return base == "ptln" || base == "partyline" || s.command == selfExe()
}

// allowedText is what a refusal inside says the boundary allows.
func (l mcpLimit) allowedText() string {
	return "the boundary " + l.where + " allows " + listed("the MCP server", l.allowed) + " besides Partyline's own"
}

// Configuration supplied at launch is absent from the scanners. Claims must
// participate in its restart tag even when no configured server was withheld.
func hasLaunchMCPDefinitions(argv []string) bool {
	for _, a := range argv[:optionEnd(argv)] {
		if a == "--mcp-config" || strings.HasPrefix(a, "--mcp-config=") ||
			strings.Contains(a, "mcp_servers") && !codexMCPDisable(strings.TrimPrefix(strings.TrimPrefix(a, "--config="), "-c")) {
			return true
		}
	}
	return false
}
