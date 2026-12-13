package main

import (
	"slices"
	"strings"
)

// Restart to apply, and closing a session: the other two plans (boundary_manage_plan.go says how a
// plan is shown, confirmed and done).
//
// Restarting a boundary restarts, on the same conversation and model, every session in it that
// started under other rules, and every session elsewhere that can still read its folders (their
// read block was set before the folders, or their copies, existed). A session in it the rules no
// longer allow is closed, as moving its folder in would close it: it is never switched to another
// engine or model.

// boundaryRestartPlan is what restarting g does, given the open sessions.
func boundaryRestartPlan(g boundaryGroup, rows []tmuxMenuItem) boundPlan {
	p := boundPlan{kind: "restart"}
	for _, it := range rows {
		state := rulesState(it, g)
		if it.paneID == "" || !it.bound.in || it.bound.group != g.key() || state == rulesCurrent {
			continue
		}
		model, unknown, why := boundaryModelIn(g, it)
		if why != "" {
			p.steps = append(p.steps, boundStep{kind: stepClose, it: it, why: why})
			continue
		}
		note, ok := restartNote(it, model)
		kind := stepRestart
		switch {
		case ok && state == rulesUnknown:
			note += ", to be sure it runs under the rules as they are now (which rules it started under was not recorded)"
		case ok:
			note += ", under its rules as they are now"
		}
		if ok && unknown != "" {
			note += " (" + unknown + ")"
		}
		if !ok {
			kind, note = stepKeep, note+": left running under the rules it started with"
		}
		p.steps = append(p.steps, boundStep{kind: kind, it: it, model: model, why: note})
	}
	stale, _ := staleHere(rows, g)
	for _, it := range stale {
		if slices.ContainsFunc(p.steps, func(s boundStep) bool { return s.it.paneID == it.paneID }) {
			continue // in the boundary, and restarted to apply its rules already
		}
		model := it.launchModel
		if model == "" {
			model = it.model
		}
		indexOnly := !slices.Contains(it.staleFor, g.key())
		note, ok := restartNote(it, model)
		switch {
		case ok && slices.Contains(it.staleFor, staleMCP):
			note += " · then gets only the MCP servers the boundaries give it"
		case ok && indexOnly:
			note += " · it reads no boundary: the search index is then kept from it"
		case !ok && indexOnly:
			note += ": left running, can read the search index until restarted"
		case !ok:
			note += ": left running, can read the folders until restarted"
		}
		kind := stepBlock
		if !ok {
			kind = stepStale
		}
		p.steps = append(p.steps, boundStep{kind: kind, it: it, model: model, why: note})
	}
	return p
}

// planRestart is the plan for restarting the boundary of that name.
func (a *boundaryActs) planRestart(name string) (boundPlan, boundaryGroup, error) {
	groups := a.groups()
	gi, err := findGroup(groups, name)
	if err != nil {
		return boundPlan{}, boundaryGroup{}, err
	}
	return boundaryRestartPlan(groups[gi], a.fresh()), groups[gi], nil
}

// restartNow restarts g as shown, after a fresh check.
func (a *boundaryActs) restartNow(g boundaryGroup, shown boundPlan) (boundaryResult, boundPlan) {
	return a.confirmed(shown, g.key(), boundaryRestartPlan, false)
}

// boundaryClosePlan is what closing it does: its pane closes, and its conversation is kept by its
// engine.
func boundaryClosePlan(it tmuxMenuItem) boundPlan {
	why := "its tab closes; the conversation is kept by " + menuEngine(it)
	if id := menuConversation(it); id != "" {
		why += " (`ptln llms resume " + id + "` opens it again)"
	}
	return boundPlan{kind: "close", steps: []boundStep{{kind: stepClose, it: it, why: why}}}
}

// planClose is the plan for closing the session ref names, with its boundary (empty when none).
func (a *boundaryActs) planClose(ref string) (boundPlan, tmuxMenuItem, boundaryGroup, error) {
	rows := a.fresh()
	it, err := boundarySessionRef(rows, ref)
	if err != nil {
		return boundPlan{}, it, boundaryGroup{}, err
	}
	var g boundaryGroup
	for _, h := range a.groups() {
		if it.bound.in && h.key() == it.bound.group {
			g = h
		}
	}
	return boundaryClosePlan(it), it, g, nil
}

// closeNow closes the session in pane as shown, after a fresh check that it is the same one.
func (a *boundaryActs) closeNow(pane string, shown boundPlan) boundaryResult {
	rows := a.fresh()
	ci := slices.IndexFunc(rows, func(it tmuxMenuItem) bool { return it.paneID == pane })
	if ci < 0 {
		return boundaryResult{Changed: true, Note: "the session is no longer open. Nothing was done"}
	}
	if !samePlan(shown, boundaryClosePlan(rows[ci])) {
		return boundaryResult{Changed: true, Note: "tab " + rows[ci].num + " now runs another session than the one shown. Nothing was done"}
	}
	if err := a.close(rows[ci]); err != nil {
		return boundaryResult{Note: firstLineOf(err.Error()), Failed: []string{"tab " + rows[ci].num + ": " + firstLineOf(err.Error())}}
	}
	return boundaryResult{Closed: 1, Note: "tab " + rows[ci].num + " closed."}
}

// boundaryWhyIn says why a session is in g: its folder is, and which sessions taking that folder out
// would free.
func boundaryWhyIn(it tmuxMenuItem, g boundaryGroup, rows []tmuxMenuItem) (folder, why string, frees []string) {
	folder = it.bound.path
	for _, r := range rows {
		if r.paneID != "" && r.bound.in && r.bound.path == folder {
			frees = append(frees, rowRef(r))
		}
	}
	return folder, "it is in " + g.title() + " because its folder is (" + tildeHome(folder) + ")", frees
}

// freesText is the tabs taking a folder out frees, as a line names them.
func freesText(tabs []string) string { return strings.Join(tabs, ", ") }

// boundaryRestartOnePlan is restarting one session in g on its conversation and the model it is
// on, under g's rules as they are now. It is refused when the rules no longer allow the session
// (the launch would be refused) or its conversation cannot be resumed.
func boundaryRestartOnePlan(it tmuxMenuItem, g boundaryGroup) boundPlan {
	model, unknown, why := boundaryModelIn(g, it)
	if why != "" {
		return boundPlan{kind: "restart", refuse: why + ": a restart would be refused. Close it, or edit the rules"}
	}
	note, ok := restartNote(it, model)
	if !ok {
		return boundPlan{kind: "restart", refuse: "it cannot be restarted on its conversation: " + note}
	}
	if unknown != "" {
		note += " (" + unknown + ")"
	}
	return boundPlan{kind: "restart", steps: []boundStep{{kind: stepRestart, it: it, model: model, why: note}}}
}

// restartOneNow restarts the session in pane as shown, after a fresh check.
func (a *boundaryActs) restartOneNow(pane string, g boundaryGroup, shown boundPlan) (boundaryResult, boundPlan) {
	return a.confirmed(shown, g.key(), func(g boundaryGroup, rows []tmuxMenuItem) boundPlan {
		ci := slices.IndexFunc(rows, func(it tmuxMenuItem) bool { return it.paneID == pane })
		if ci < 0 {
			return boundPlan{refuse: "the session is no longer open"}
		}
		return boundaryRestartOnePlan(rows[ci], g)
	}, false)
}
