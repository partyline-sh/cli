package main

import (
	"net/http"
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// What the Boundaries page reads: the list and one boundary.

// webCandidate is a session in no boundary that could be moved into one, and whether its rules
// allow it there (boundaryAllowsRow), said before any plan is asked for.
type webCandidate struct {
	Session boundarySession `json:"session"`
	Allowed bool            `json:"allowed"`
	Why     string          `json:"why,omitempty"`
}

// boundaryWebOne is one boundary (?b=<key or name>): what `ptln boundary show --json` gives, its
// MCP list, and the sessions in no boundary that could move in.
func boundaryWebOne(w http.ResponseWriter, r *http.Request) {
	sum, rows := boundaryWebActs().summaryRows()
	if sum.Problem != "" {
		bwRefuse(w, http.StatusConflict, sum.Problem)
		return
	}
	b, g, err := sum.find(r.URL.Query().Get("b"))
	if err != nil {
		bwRefuse(w, http.StatusNotFound, err.Error())
		return
	}
	cands := []webCandidate{}
	for _, it := range rows {
		if !slices.ContainsFunc(sum.Outside, func(s boundarySession) bool { return s.Pane == it.paneID && it.paneID != "" }) {
			continue
		}
		_, why := boundaryAllowsRow(g, it)
		cands = append(cands, webCandidate{Session: sessionOf(it, nil), Allowed: why == "", Why: why})
	}
	emptyRule, _ := boundaryEmptyFix(g)
	bwJSON(w, http.StatusOK, map[string]any{
		"empty_rule": emptyRule,
		"boundary":   webBoundary{boundaryInfo: b, MCP: append([]string{}, g.MCP...)}, "candidates": cands,
		"home": bwHome(), "off_short": boundaryOffShort, "engines": eng.Names(), "unavailable_engines": boundaryUnavailableEngines(),
		"named": g.Name != "", // the name is its own, not its first folder's
	})
}

// bwOffList is boundaryOffList as names and sentences.
func bwOffList() []webOff {
	var out []webOff
	for _, line := range strings.Split(boundaryOffList, "\n")[1:] {
		if name, text, ok := strings.Cut(strings.TrimSpace(line), ": "); ok {
			out = append(out, webOff{Name: name, Text: text})
		}
	}
	return out
}

func bwBoundaries(sum boundarySummary) []webBoundary {
	out := []webBoundary{}
	for i, b := range sum.Boundaries {
		out = append(out, webBoundary{boundaryInfo: b, MCP: append([]string{}, sum.groups[i].MCP...)})
	}
	return out
}

// boundaryWebList is the Boundaries list: what `ptln boundary ls --json` gives, with each
// boundary's MCP list and what is off inside every boundary.
func boundaryWebList(w http.ResponseWriter, _ *http.Request) {
	sum := boundaryWebActs().summary()
	defaults, err := boundaryNewGroup(nil, "boundary", nil)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	bwJSON(w, http.StatusOK, map[string]any{
		"defaults": map[string]policyMode{"engines_mode": modeOf(defaults.EnginesMode), "models_mode": modeOf(defaults.ModelsMode), "mcp_mode": modeOf(defaults.MCPMode)},
		"problem":  sum.Problem, "home": bwHome(), "boundaries": bwBoundaries(sum), "outside": sum.Outside,
		"unreadable": sum.Unreadable, "off": bwOffList(), "limits": strings.Split(strings.TrimSpace(boundaryLimits), "\n"),
		"engines": eng.Names(), "unavailable_engines": boundaryUnavailableEngines(),
	})
}
