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
		stale := false
		state.staleFor = nil
		if s, ok := running[it.paneID]; ok {
			cov, _, shown := s.coverage()
			if stale = shown && cov == "restart needed"; stale {
				state.staleFor = staleGroups(s, set.groups, reach)
			}
		}
		state.stale, state.note = stale, boundaryRowNote(set, it, stale)
		if len(state.staleFor) == 1 && state.staleFor[0] == staleIndex {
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

// staleGroups is the keys of the boundaries s can still read, and staleIndex when it can read
// the search index; [staleUnknown] when that cannot be worked out.
func staleGroups(s runningSession, groups []boundaryGroup, reach map[string][]string) (keys []string) {
	paths, err := s.unblocked()
	if err != nil {
		return []string{staleUnknown}
	}
	index := slices.Index(paths, resolveDir(searchDir()))
	if index >= 0 {
		paths = slices.Delete(slices.Clone(paths), index, index+1)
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
