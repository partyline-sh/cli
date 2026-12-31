package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// Empty modes are legacy lists. Never infer a mode from a list item.
type policyMode string

const (
	policyAny  policyMode = "any"
	policyList policyMode = "list"
)

func modeOf(m policyMode) policyMode {
	if m == "" {
		return policyList
	}
	return m
}
func parsePolicy(raw string) (policyMode, []string) {
	raw = strings.TrimSpace(raw)
	if strings.EqualFold(raw, "any") {
		return policyAny, []string{}
	}
	return "", splitList(strings.TrimPrefix(raw, "list:"))
}
func policyFlag(mode policyMode, list []string) string {
	if mode == policyAny {
		return "any"
	}
	raw := strings.Join(list, ",")
	if strings.EqualFold(raw, "any") || strings.EqualFold(raw, "none") || strings.HasPrefix(raw, "list:") {
		return "list:" + raw
	}
	return raw
}
func policyText(mode policyMode, list []string, noun string) string {
	if mode == policyAny {
		return "any " + noun
	}
	return noneOr(list)
}

// Availability requires both the read block and an MCP enforcement path.
// Keep legacy explicit lists unchanged; this controls the opt-in any mode.
func boundaryEngineReason(name string) string {
	if !slices.Contains(blockedEngines, name) {
		return "Partyline cannot enforce the read block for " + name
	}
	if boundaryMCPEnforced(name) {
		return ""
	}
	return "Partyline reads no MCP configuration of " + name + " and cannot restrict its MCP servers"
}
func boundaryUnavailableEngines() map[string]string {
	out := map[string]string{}
	for _, name := range eng.Names() {
		if why := boundaryEngineReason(name); why != "" {
			out[name] = why
		}
	}
	return out
}
func (g boundaryGroup) engineChoices() []string { return g.rules(boundaryFolder{}).engineChoices() }
func (b boundary) engineChoices() []string {
	if b.EnginesMode != policyAny {
		return b.Engines
	}
	var out []string
	for _, name := range eng.Names() {
		if boundaryEngineReason(name) == "" {
			out = append(out, name)
		}
	}
	return out
}
func startModelLabel(g boundaryGroup, model string) string {
	if model == "" {
		return "engine's own default"
	}
	if model == g.DefaultModel && g.ModelsMode == policyAny {
		return model + " (boundary default)"
	}
	return model
}
func defaultModelLabel(mode policyMode) string {
	if mode == policyAny {
		return "engine's own default"
	}
	return "Require a model at launch"
}

// boundaryEmptyFix names exactly the first empty rule to repair. The returned
// flags go through the same edit API in the CLI, web and menu.
func boundaryEmptyFix(g boundaryGroup) (rule string, flags map[string]string) {
	if g.EnginesMode != policyAny && len(g.Engines) == 0 {
		return "engines", map[string]string{"--engines": "any"}
	}
	if g.ModelsMode != policyAny && len(g.Models) == 0 {
		return "models", map[string]string{"--models": "any"}
	}
	return "", nil
}
func boundaryFixCommand(g boundaryGroup) string {
	rule, _ := boundaryEmptyFix(g)
	if rule == "" {
		return ""
	}
	target := "--boundary " + quoteArg(g.Name)
	if len(g.Folders) > 0 {
		target = quoteArg(g.Folders[0].Path)
	}
	return fmt.Sprintf("ptln boundary edit %s --%s any", target, rule)
}

func sortedMapKeys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func startModelLabels(g boundaryGroup, engine string, listed []string) map[string]string {
	out := map[string]string{}
	for _, m := range startModels(g, engine, listed) {
		out[m] = startModelLabel(g, m)
	}
	return out
}

// boundaryRepairEmpty applies the one-step repair through the shared save action.
func boundaryRepairEmpty(acts *boundaryActs, g boundaryGroup) (string, error) {
	rule, _ := boundaryEmptyFix(g)
	if rule == "" {
		return "", fmt.Errorf("boundary has no empty engine or model rule")
	}
	printed, err := acts.repair(g, rule)
	if err != nil {
		return "", err
	}
	return "Allowed any " + strings.TrimSuffix(rule, "s") + "; repaired empty " + rule + " rule.\n" + printed, nil
}

func mcpPolicyFlag(mode policyMode, list []string) string {
	if mode == policyAny {
		return "any"
	}
	return mcpFlag(list)
}
