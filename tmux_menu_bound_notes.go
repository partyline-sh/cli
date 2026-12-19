package main

import (
	"slices"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// What a session row in no boundary says about the boundaries: it was started in a folder above
// one (so no boundary restricts it, and it works over that boundary's files), and whether the
// read block covers it. The coverage is runningSession.coverage, the answer `ptln boundary check`
// gives; it is read with the session scan, off the paint path, and only while a boundary is
// declared.

// menuCoverage is each pane's coverage state; a variable so a test can stand in for tmux.
var menuCoverage = func() map[string]runningSession {
	out := map[string]runningSession{}
	for _, s := range runningSessions() {
		out[s.pane] = s
	}
	return out
}

// menuBoundaryNotes adds each session row's note and stale mark to the scan's answer.
func menuBoundaryNotes(items []tmuxMenuItem, out menuStatuses) {
	set := loadBoundaries()
	if set.broken != nil || len(set.list) == 0 {
		return
	}
	running := menuCoverage()
	reach := map[string][]string{} // each boundary's paths, worked out once a session needs them
	for _, it := range items {
		if it.paneID == "" {
			continue
		}
		state, ok := out[it.paneID]
		if !ok {
			state = out[it.sessKey]
		}
		stale, forMCP := false, false
		state.staleFor = nil
		if s, ok := running[it.paneID]; ok {
			cov, detail, shown := s.coverage()
			stale, forMCP = shown && cov == "restart needed", strings.HasPrefix(detail, mcpCoverDetail)
			switch {
			case stale && forMCP:
				state.staleFor = append(mcpStaleGroups(s, set.groups), staleMCP)
			case stale:
				state.staleFor = staleGroups(s, set.groups, reach)
			}
		}
		state.stale, state.note = stale, boundaryRowNote(set, it, stale)
		switch {
		case forMCP && stale:
			state.note = strings.Replace(state.note, "restart to block", "restart for its MCP servers", 1)
		case len(state.staleFor) == 1 && state.staleFor[0] == staleIndex:
			state.note = strings.Replace(state.note, "restart to block", "restart to block the search index", 1)
		}
		out[it.paneID] = state
	}
}

// staleUnknown is the staleFor of a session whose unblocked paths cannot be worked out.
const staleUnknown = "?"

// staleIndex is the staleFor of a session that can still read the conversation search index
// (search_member.go), which is no boundary's: it is offered for restart on every boundary's
// screen and never said to read a boundary.
const staleIndex = "\x00search-index"

// staleMCP is in the staleFor of a session that needs a restart for its MCP servers.
const staleMCP = "\x00mcp"

// mcpStaleGroups is the boundaries a session's MCP restart is for: the ones it works in, else
// every boundary that claims a server.
func mcpStaleGroups(s runningSession, groups []boundaryGroup) []string {
	dir := s.spec.Dir
	if dir == "" {
		dir = s.startDir
	}
	var keys []string
	if b, err := boundaryFor(dir); err == nil && b != nil {
		return []string{b.Group}
	}
	for _, g := range groups {
		if len(g.MCP) > 0 {
			keys = append(keys, g.key())
		}
	}
	return keys
}

// staleGroups is the keys of the boundaries s can still read, and staleIndex when it can read
// the search index; [staleUnknown] when that cannot be worked out.
func staleGroups(s runningSession, groups []boundaryGroup, reach map[string][]string) (keys []string) {
	paths, err := s.unblocked()
	if err != nil {
		return []string{staleUnknown}
	}
	index := -1
	for _, own := range []string{resolveDir(searchDir()), resolveDir(mcpConfigDir())} { // partyline's own, no boundary's
		if i := slices.Index(paths, own); i >= 0 {
			paths, index = slices.Delete(slices.Clone(paths), i, i+1), i
		}
	}
	defer func() {
		if index >= 0 {
			keys = append(keys, staleIndex) // after the boundaries it can read
		}
	}()
	for _, g := range groups {
		r, ok := reach[g.key()]
		if !ok {
			r = groupReach(g)
			reach[g.key()] = r
		}
		if reaches(paths, r) {
			keys = append(keys, g.key())
		}
	}
	return keys
}

// boundaryRowNote is the note itself: "" for a row that has nothing to say.
func boundaryRowNote(set boundarySet, it tmuxMenuItem, stale bool) string {
	above := boundaryTitlesBeneath(set, it.dir)
	switch {
	case len(above) == 0 && stale:
		return "restart to block"
	case len(above) == 0:
		return ""
	case stale:
		return "started above " + strings.Join(above, ", ") + " · restart to block"
	case !slices.Contains(blockedEngines, menuEngine(it)):
		return "started above " + strings.Join(above, ", ") + " · not blocked"
	}
	return "started above " + strings.Join(above, ", ") + " · read-blocked"
}

// boundaryTitlesBeneath names the boundaries with a folder inside dir.
func boundaryTitlesBeneath(set boundarySet, dir string) []string {
	if dir == "" {
		return nil
	}
	at := resolveDir(dir)
	var names []string
	for _, g := range set.groups {
		for _, f := range g.Folders {
			if pathUnder(f.Path, at) && !slices.Contains(names, g.title()) {
				names = append(names, g.title())
			}
		}
	}
	return names
}

// menuEngine is the engine a row runs, by its spec or its program.
func menuEngine(it tmuxMenuItem) string {
	if e, ok := eng.ForProgram(it.engine); ok {
		return e.Name
	}
	return it.engine
}
