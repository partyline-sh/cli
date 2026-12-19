package main

import (
	"strings"
	"time"
)

// What the launcher's tree leaves folded until asked: runs of sessions nobody named, and the
// projects nobody has used in a month. Both are still there: → unfolds a run, and the old
// projects' row expands like a project.

// oldProjectsKey is the row the old projects fold under; no path is spelled like it.
const oldProjectsKey = "\x00old"

// oldProjectAfter is how long since a project was last used before it folds away.
const oldProjectAfter = 30 * 24 * time.Hour

// codexBoilerplate is how the title of a Codex session starts when its first message was the
// AGENTS.md preamble Codex sends itself, not something the person typed.
const codexBoilerplate = "# AGENTS.md instructions"

// skillBoilerplate is how a title starts, on any engine, when the opening turn was the body of a
// skill the engine loaded.
const skillBoilerplate = "Base directory for this skill:"

// untitled says a session has no name of its own to list it by: none given here, and a title
// that is only boilerplate.
func (m *aiMenu) untitled(s aiSession) bool {
	if strings.TrimSpace(m.meta[s.ID].Name) != "" {
		return false
	}
	title := strings.TrimSpace(s.Title)
	return strings.HasPrefix(title, skillBoilerplate) || (s.Tool == "codex" && strings.HasPrefix(title, codexBoilerplate))
}

func (m *aiMenu) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// foldOldProjects splits the projects, in list order, into those shown and those last used over
// oldProjectAfter ago, which fold under one row. Only the default order folds (it puts them last
// anyway; "oldest first" asks to see them), a search shows everything it matches, and a project
// with a running, pinned or selected-for-opening session is never old. One old project is not
// worth a row saying so.
func (m *aiMenu) foldOldProjects(order []string) (shown, old []string) {
	if m.sort != sortRecent || strings.TrimSpace(m.query) != "" {
		return order, nil
	}
	cutoff := m.clock().Add(-oldProjectAfter)
	recent := map[string]bool{}
	for _, s := range m.view {
		if t := m.lastUsed(s); t.IsZero() || t.After(cutoff) || m.live[s.ID] || s.Live || m.meta[s.ID].Pinned || m.marked[s.ID] {
			recent[s.projKey()] = true
		}
	}
	for _, k := range order {
		if recent[k] {
			shown = append(shown, k)
		} else {
			old = append(old, k)
		}
	}
	if len(old) < 2 {
		return order, nil
	}
	return shown, old
}

// sessionRows is a project's sessions (indexes into m.view, in view order) as rows, a run of
// untitled ones folded into its first: "untitled  + 4 more untitled". A running, pinned or
// selected session is never folded away, a search shows what it matched, and → on the row
// unfolds the project's runs (unfold).
func (m *aiMenu) sessionRows(proj string, idxs []int, group bool) []treeRow {
	var rows []treeRow
	fold := strings.TrimSpace(m.query) == "" && !m.unfolded[proj]
	foldable := func(i int) bool {
		s := m.view[i]
		return fold && m.untitled(s) && !m.live[s.ID] && !s.Live && !m.meta[s.ID].Pinned && !m.marked[s.ID]
	}
	for n := 0; n < len(idxs); n++ {
		row := treeRow{proj: proj, sessIdx: idxs[n], group: group}
		if foldable(idxs[n]) {
			for n+1 < len(idxs) && foldable(idxs[n+1]) {
				n++
				row.more++
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// unfold shows each session of the project's untitled runs on its own row, keeping the cursor on
// the session the folded row stood for.
func (m *aiMenu) unfold(r treeRow) {
	if m.unfolded == nil {
		m.unfolded = map[string]bool{}
	}
	m.unfolded[r.proj] = true
	id := m.view[r.sessIdx].ID
	m.buildRows()
	m.selectByID(id)
	m.clampScroll()
}
