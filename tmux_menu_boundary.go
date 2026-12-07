package main

import "github.com/mattn/go-runewidth"

// The ctrl-\ menu and data boundaries. A session whose folder is in a boundary shows a lock and
// the boundary's label where its status is; with the row selected, a line under the heading
// names the models the boundary allows. A session its engine records on a model outside the
// list reads OUTSIDE ITS BOUNDARY (boundary_watch.go). The marks arrive with the session scan,
// off the paint path: with a boundary declared, membership costs a git process.

const menuOutsideBoundary = "OUTSIDE ITS BOUNDARY"

// menuBoundaryStates adds each session row's mark to the scan's answer, and reports a session
// found outside its boundary (once: boundaryReportOutside).
func menuBoundaryStates(items []tmuxMenuItem, out menuStatuses) {
	for _, it := range items {
		state, ok := out[it.paneID]
		if !ok {
			state = out[it.sessKey]
		}
		if state.bound = boundaryMarkFor(it, state.model); !state.bound.in {
			continue
		}
		if state.bound.outside {
			boundaryReportOutside(it, state.bound)
		}
		out[it.paneID] = state
	}
}

// menuBoundaryStatus is a session row's status with its boundary in front: the lock and label,
// or the warning and the model when it is outside. The colour is the row's own, or danger.
func menuBoundaryStatus(st gateStyle, it tmuxMenuItem, motion surfaceMotion, color, status string) (string, string) {
	if !it.bound.in && it.boundNote != "" {
		if status != "" {
			return st.th.Warning, it.boundNote + " · " + status
		}
		return st.th.Warning, it.boundNote
	}
	if !it.bound.in {
		return color, status
	}
	lock := "🔒 "
	if motion.prefs.ASCII {
		lock = "[boundary] "
	}
	mark := lock + it.bound.label
	if it.bound.outside {
		color, mark = st.th.Danger, menuOutsideBoundary+" · on "+it.bound.model
	}
	if status != "" {
		mark += " · " + status
	}
	return color, mark
}

// menuBoundaryDetail is the line shown under the heading while a boundary session is selected.
func menuBoundaryDetail(st gateStyle, it tmuxMenuItem, motion surfaceMotion, w int) string {
	lock := "🔒"
	if motion.prefs.ASCII {
		lock = "[boundary]"
	}
	line := lock + " " + it.bound.label + " allows " + it.bound.allows
	switch {
	case it.bound.outside:
		line = menuOutsideBoundary + ": on " + it.bound.model + "; " + it.bound.label + " allows " + it.bound.allows
	case it.bound.model != "":
		line += " · on " + it.bound.model
	}
	return st.muted(runewidth.Truncate(line, w, "…"))
}
