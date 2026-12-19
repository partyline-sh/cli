package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// Managing the boundaries: what each boundary is doing now (its status and the sessions in it),
// worked out in one place for the ctrl-\ menu's Boundaries screen, `ptln boundary ls|show` and the
// web page. The values here are plain data with JSON names; nothing in them is drawn.
//
// A session is in a boundary because its folder is. Its status:
//   - ok: every session in it runs under its current rules and nothing elsewhere can still read it
//   - needs restart: a session in it started under other rules (or before its folder joined), or a
//     session elsewhere can still read its folders; a restart on the same conversation fixes it
//   - unknown: a session in it started before partyline recorded the rules a session runs under,
//     so whether it runs under these cannot be said; a restart checks it (restart to check)
//   - blocked: nothing can start in it (no engine or no model allowed), or a session in it runs on a
//     model it does not allow, which a restart cannot fix

// The statuses.
const (
	boundaryOK      = "ok"
	boundaryRestart = "needs restart"
	boundaryBlocked = "blocked"
	boundaryUnknown = "unknown" // a session in it started before its rules were recorded: restart to check
)

// The states of a session's rules.
const (
	rulesCurrent = "current"
	rulesApply   = "restart to apply"
	rulesUnknown = "not known"
)

// boundarySession is one open session, as the summary and the plans name it.
type boundarySession struct {
	Tab          string `json:"tab"`                    // the window number the menu shows
	Ref          string `json:"ref"`                    // tab, or tab.n for a session of a split window
	Pane         string `json:"pane"`                   // the tmux pane
	Key          string `json:"key,omitempty"`          // partyline's session key
	Conversation string `json:"conversation,omitempty"` // the engine's own id for it
	Title        string `json:"title"`
	Engine       string `json:"engine"`
	Model        string `json:"model,omitempty"` // the model it is on, "" when not known
	State        string `json:"state,omitempty"` // waiting (needs you), active (working), idle; "" not known
	Folder       string `json:"folder,omitempty"`
	Boundary     string `json:"boundary,omitempty"` // the name of the boundary it is in
	Rules        string `json:"rules,omitempty"`    // in a boundary: current, restart to apply, not known
	Outside      bool   `json:"outside,omitempty"`  // on a model its boundary does not allow
	Note         string `json:"note,omitempty"`     // in no boundary: started above one, restart to block
}

// boundaryInfo is one boundary with its status.
type boundaryInfo struct {
	MCP                []string          `json:"mcp"`
	UnavailableEngines map[string]string `json:"unavailable_engines"`
	EnginesMode        policyMode        `json:"engines_mode,omitempty"`
	ModelsMode         policyMode        `json:"models_mode,omitempty"`
	MCPMode            policyMode        `json:"mcp_mode,omitempty"`
	Name               string            `json:"name"`
	Key                string            `json:"key"` // names it within one reading (boundaryGroup.key)
	Engines            []string          `json:"engines"`
	Models             []string          `json:"models"`
	DefaultModel       string            `json:"default_model,omitempty"`
	Folders            []string          `json:"folders"`
	Missing            []string          `json:"missing_folders,omitempty"` // folders no longer on disk
	Status             string            `json:"status"`
	Why                string            `json:"why,omitempty"`
	ToRestart          int               `json:"to_restart"` // sessions here to apply, and elsewhere to block
	Sessions           []boundarySession `json:"sessions"`
	Elsewhere          []boundarySession `json:"restart_elsewhere"` // running elsewhere, can still read its folders
	Unknown            int               `json:"restart_unknown,omitempty"`
}

// boundarySummary is every boundary and the sessions in none.
type boundarySummary struct {
	Boundaries []boundaryInfo    `json:"boundaries"`
	Outside    []boundarySession `json:"not_in_a_boundary"`
	Unreadable []boundarySession `json:"membership_unknown,omitempty"` // whose boundary could not be read
	Problem    string            `json:"problem,omitempty"`            // the boundaries file cannot be used
	groups     []boundaryGroup   // as read, for the callers that act
}

// sessionOf is a row as the summary names it.
func sessionOf(it tmuxMenuItem, g *boundaryGroup) boundarySession {
	s := boundarySession{Tab: it.num, Ref: rowRef(it), Pane: it.paneID, Key: it.sessKey, Conversation: it.nativeID, Title: strings.TrimSpace(strings.TrimSuffix(it.label, "  ◀")),
		Engine: menuEngine(it), Model: it.model, State: it.status, Folder: it.dir, Note: it.boundNote}
	if it.launchModel != "" && s.Model == "" {
		s.Model = it.launchModel
	}
	if g != nil {
		s.Boundary, s.Rules, s.Outside, s.Note = g.title(), rulesState(it, *g), it.bound.outside, ""
		if it.bound.model != "" {
			s.Model = it.bound.model
		}
	}
	return s
}

// rulesState says whether a session in g runs under g's rules as they are now.
func rulesState(it tmuxMenuItem, g boundaryGroup) string {
	switch it.rulesTag {
	case "":
		return rulesUnknown
	case g.rulesHash():
		return rulesCurrent
	}
	return rulesApply
}

// boundarySummaryOf works the summary out from the boundaries and the open sessions, as the
// session scan marked them (boundaryMark, staleFor). exists says whether a folder is on disk.
func boundarySummaryOf(groups []boundaryGroup, rows []tmuxMenuItem, exists func(string) bool) boundarySummary {
	sum := boundarySummary{groups: groups, Boundaries: []boundaryInfo{}, Outside: []boundarySession{}}
	known := map[string]bool{}
	for _, g := range groups {
		known[g.key()] = true
	}
	for _, it := range rows {
		if it.paneID == "" || it.engine == "" || plainShell([]string{it.engine}) {
			continue
		}
		switch {
		case it.bound.in && it.bound.path == "":
			sum.Unreadable = append(sum.Unreadable, sessionOf(it, nil))
		case !it.bound.in || !known[it.bound.group]:
			sum.Outside = append(sum.Outside, sessionOf(it, nil))
		}
	}
	for _, g := range groups {
		sum.Boundaries = append(sum.Boundaries, boundaryInfoOf(g, rows, exists))
	}
	return sum
}

// boundaryInfoOf is one boundary's entry.
func boundaryInfoOf(g boundaryGroup, rows []tmuxMenuItem, exists func(string) bool) boundaryInfo {
	info := boundaryInfo{Name: g.title(), Key: g.key(), Engines: slices.Clone(g.engineChoices()), Models: slices.Clone(g.Models), DefaultModel: g.DefaultModel, EnginesMode: modeOf(g.EnginesMode), ModelsMode: modeOf(g.ModelsMode), MCPMode: modeOf(g.MCPMode), MCP: slices.Clone(g.MCP), UnavailableEngines: boundaryUnavailableEngines(),
		Folders: []string{}, Sessions: []boundarySession{}, Elsewhere: []boundarySession{}}
	for _, f := range g.Folders {
		info.Folders = append(info.Folders, f.Path)
		if exists != nil && !exists(f.Path) {
			info.Missing = append(info.Missing, f.Path)
		}
	}
	var outside []string
	apply, unknownRules := 0, 0
	for _, it := range rows {
		if it.paneID == "" || !it.bound.in || it.bound.group != g.key() {
			continue
		}
		s := sessionOf(it, &g)
		info.Sessions = append(info.Sessions, s)
		switch {
		case s.Outside:
			outside = append(outside, "tab "+s.Ref+" on "+s.Model)
		case s.Rules == rulesApply:
			apply++
		case s.Rules == rulesUnknown:
			unknownRules++
		}
	}
	stale, unknown := staleHere(rows, g)
	// Sessions that can read only the search index are restarted by ⇧R on any boundary's screen,
	// but are no boundary's to count.
	stale = slices.DeleteFunc(stale, func(it tmuxMenuItem) bool { return !slices.Contains(it.staleFor, g.key()) })
	for _, it := range stale {
		info.Elsewhere = append(info.Elsewhere, sessionOf(it, nil))
	}
	info.Unknown, info.ToRestart = unknown, apply+unknownRules+len(stale)
	info.Status = boundaryOK
	switch {
	case g.EnginesMode != policyAny && len(g.Engines) == 0:
		info.Status, info.Why = boundaryBlocked, "it allows no engine: nothing can start in it"
	case g.ModelsMode != policyAny && len(g.Models) == 0:
		info.Status, info.Why = boundaryBlocked, "it allows no model: nothing can start in it"
	case len(outside) > 0:
		info.Status, info.Why = boundaryBlocked, "running on a model it does not allow: "+strings.Join(outside, ", ")+". A restart is refused; close it or edit the rules"
	case info.ToRestart > 0:
		info.Status = boundaryRestart
		if unknownRules > 0 {
			info.Status = boundaryUnknown
		}
		var why []string
		if unknownRules > 0 {
			why = append(why, fmt.Sprintf("%d %s started before partyline recorded a session's rules: a restart checks %s", unknownRules, plural(unknownRules, "session here", "sessions here"), plural(unknownRules, "it", "them")))
		}
		if apply > 0 {
			why = append(why, fmt.Sprintf("%d %s started under other rules", apply, plural(apply, "session here", "sessions here")))
		}
		if len(stale) > 0 {
			why = append(why, fmt.Sprintf("%d %s elsewhere can still read its folders", len(stale), plural(len(stale), "session", "sessions")))
		}
		info.Why = strings.Join(why, "; ")
	}
	return info
}

// summary reads the boundaries and the open sessions now. A boundaries file that cannot be used
// is said, with nothing else.
func (a *boundaryActs) summary() boundarySummary {
	sum, _ := a.summaryRows()
	return sum
}

// summaryRows is summary with the rows it was worked out from, for a caller that also plans.
func (a *boundaryActs) summaryRows() (boundarySummary, []tmuxMenuItem) {
	if a.problem != nil {
		if err := a.problem(); err != nil {
			return boundarySummary{Problem: err.Error(), Boundaries: []boundaryInfo{}, Outside: []boundarySession{}}, nil
		}
	}
	groups, rows := a.groups(), a.fresh()
	return boundarySummaryOf(groups, rows, func(p string) bool { _, err := os.Stat(p); return err == nil }), rows
}

// find is the boundary of that name (or key), from the summary.
func (s boundarySummary) find(name string) (boundaryInfo, boundaryGroup, error) {
	for i, b := range s.Boundaries {
		if b.Key == name {
			return b, s.groups[i], nil
		}
	}
	gi, err := findGroup(s.groups, name)
	if err != nil {
		for i, b := range s.Boundaries { // a boundary with no name is named by its folder's
			if s.groups[i].Name == "" && strings.EqualFold(b.Name, name) {
				return b, s.groups[i], nil
			}
		}
		return boundaryInfo{}, boundaryGroup{}, err
	}
	return s.Boundaries[gi], s.groups[gi], nil
}
