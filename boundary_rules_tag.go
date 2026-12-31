package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// Which rules a running session was started under. Every launch in a pane records a short
// fingerprint of its boundary's rules on the pane (@ptln_rules), or that it started in no
// boundary; a session whose boundary's rules have changed since, or whose folder joined a
// boundary after it started, is then shown "restart to apply" (boundary_manage.go). A pane started
// by an older partyline records nothing, and is shown as not known rather than guessed at.
//
// The fingerprint covers what a launch takes from the rules: the engines, the models, the default
// model and the MCP servers the boundary allows (boundary_mcp.go), so changing any of them asks
// for a restart. A new rule a launch applies is added to rulesHash too.

// rulesOutside is the tag of a session started in no boundary.
const rulesOutside = "-"

// rulesHash fingerprints a boundary's rules; the order a list was written in does not count.
func rulesHash(b boundary) string {
	engines, models := slices.Clone(b.Engines), slices.Clone(b.Models)
	slices.Sort(engines)
	slices.Sort(models)
	values := []any{engines, models, b.DefaultModel, sortedCopy(b.MCP)}
	if b.EnginesMode == policyAny || b.ModelsMode == policyAny || b.MCPMode == policyAny {
		values = append(values, modeOf(b.EnginesMode), modeOf(b.ModelsMode), modeOf(b.MCPMode))
	}
	raw, _ := json.Marshal(values)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:6])
}

// rulesHash is the group's fingerprint, the same as each of its folders'.
func (g boundaryGroup) rulesHash() string { return rulesHash(g.rules(boundaryFolder{Path: "/"})) }

// boundaryRulesTagFor is the tag a launch of sp records: its boundary's fingerprint, rulesOutside
// in none, "" when that cannot be said (the pane then records nothing). No git runs while no
// boundary is declared, and the answer is the cached one membership keeps (boundary_cache.go).
func boundaryRulesTagFor(sp Spec) string {
	if !boundariesDeclared() {
		return rulesOutside
	}
	dir := sp.Dir
	if dir == "" {
		return ""
	}
	b, err := boundaryForCached(dir) // the launch check has just asked it
	switch {
	case err != nil:
		return ""
	case b == nil:
		return rulesOutside
	}
	return rulesHash(*b)
}

// tagBoundaryRules records on a pane the rules the session just started in it was started under.
func tagBoundaryRules(pane string, sp Spec) {
	if tag := boundaryRulesTagFor(sp); tag != "" {
		_ = tmuxCmd("set-option", "-p", "-t", pane, "@ptln_rules", tag).Run()
		return
	}
	_ = tmuxCmd("set-option", "-p", "-u", "-t", pane, "@ptln_rules").Run()
}
