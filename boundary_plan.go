package main

import (
	"os"
	"slices"
	"strings"
)

// What putting a session in a boundary does, worked out before anything is done: the session's
// folder (its repository) joins the boundary, so every session in that folder is restarted under
// the boundary's rules or closed, and every session elsewhere needs a restart to be given the
// read block for the folder. Nothing here changes a session's engine or model: a session the
// boundary would not allow is closed, and when it is the chosen one the whole step is refused.

type boundStepKind string

const (
	stepRestart boundStepKind = "restart" // in the folder, allowed: restarted on its conversation
	stepKeep    boundStepKind = "keep"    // in the folder, allowed, but its conversation cannot be resumed: left running
	stepClose   boundStepKind = "close"   // in the folder, not allowed
	stepBlock   boundStepKind = "block"   // elsewhere: restarted to be given the read block
	stepStale   boundStepKind = "stale"   // elsewhere, blockable, but not resumable: left able to read the folder
	stepNote    boundStepKind = "note"    // elsewhere, an engine with no read block
)

type boundStep struct {
	kind  boundStepKind
	it    tmuxMenuItem
	model string // the model it restarts on; "" to leave the spec's
	why   string // the line the confirmation shows
}

type boundPlan struct {
	kind    string // move, folder, restart or close: what the plan is of
	byRules bool   // refused because the boundary's rules do not allow the chosen session
	refuse  string // why the chosen session cannot be put in the boundary; "" when it can
	folder  string // the folder that joins; "" for a plan that declares nothing (a restart, a close)
	steps   []boundStep
}

// boundaryAllowsRow says whether g allows a row, and the model it runs on there.
func boundaryAllowsRow(g boundaryGroup, it tmuxMenuItem) (model, why string) {
	model, _, why = boundaryModelIn(g, it)
	return model, why
}

// unknownModelNote is what a plan says of a session whose model is not known, started on g's
// default model: a launch in g that names no model starts on it.
func unknownModelNote(g boundaryGroup) string {
	return "its model is not known here, so it starts on " + shortModel(g.DefaultModel) + ", " + g.title() + "'s default"
}

// boundaryModelIn is the model a row runs on in g, and why g does not allow it. The model is the
// one it was started on, else the one its history names. One that is not known is started on g's
// default model (note says so), as any launch in g that names none is; with no default it cannot
// be started in g, and why says the model is not known.
func boundaryModelIn(g boundaryGroup, it tmuxMenuItem) (model, note, why string) {
	engine := menuEngine(it)
	if !g.rules(boundaryFolder{}).allowsEngine(engine) {
		return "", "", engine + " is not allowed in " + g.title()
	}
	model = it.launchModel
	if model == "" {
		model = it.model
	}
	if model == "" && engine == "opencode" {
		home, _ := os.UserHomeDir()
		id := ""
		if strings.HasPrefix(it.sessKey, "ses_") {
			id = it.sessKey
		}
		model = opencodeSessionModel(home, id, it.dir)
	}
	rules := g.rules(boundaryFolder{Path: "/"})
	switch {
	case model == "" && engine != "opencode" && g.DefaultModel != "":
		return g.DefaultModel, unknownModelNote(g), ""
	case model == "" && engine != "opencode" && g.ModelsMode == policyAny:
		return "", "engine's own default", ""
	case model == "":
		return "", "", "model unknown: its model is not known here, and " + g.title() + " has no default model to start it on"
	case !rules.allowsModel(model):
		return model, "", shortModel(model) + " is not on " + g.title() + "'s model list"
	}
	return model, "", ""
}

// boundaryPlanFor is what putting chosen in g does, given every open session and the folder that
// joins (the repository chosen works in). in says whether a session's folder will be in that
// folder once it has joined (boundaryJoinMember); an error leaves that session alone, said. A
// chosen with no pane is a folder joining on its own (the boundary form's Folders): nothing is
// refused for it.
func boundaryPlanFor(chosen tmuxMenuItem, g boundaryGroup, folder string, rows []tmuxMenuItem, in func(dir string) (bool, error)) boundPlan {
	plan := boundPlan{kind: "move", folder: folder}
	if chosen.paneID == "" {
		plan.kind = "folder"
	}
	if _, why := boundaryAllowsRow(g, chosen); why != "" && chosen.paneID != "" {
		plan.refuse, plan.byRules = why, true
		return plan
	}
	var ordered []tmuxMenuItem
	if chosen.paneID != "" {
		ordered = append(ordered, chosen)
	}
	for _, it := range rows {
		if it.paneID != "" && it.paneID != chosen.paneID {
			ordered = append(ordered, it)
		}
	}
	for _, it := range ordered {
		if it.engine == "" || plainShell([]string{it.engine}) {
			continue // a shell starts no model and reads nothing a boundary can keep from it
		}
		inside, err := in(it.dir)
		if err != nil {
			plan.steps = append(plan.steps, boundStep{kind: stepNote, it: it, why: "left as it is: whether it is in this folder cannot be worked out (" + firstLineOf(err.Error()) + ")"})
			continue
		}
		if inside {
			model, unknown, why := boundaryModelIn(g, it)
			if why != "" {
				plan.steps = append(plan.steps, boundStep{kind: stepClose, it: it, why: why})
				continue
			}
			note, ok := restartNote(it, model)
			kind := stepRestart
			if !ok {
				kind, note = stepKeep, note+": left running, under the boundary's rules from its next start"
			} else if unknown != "" {
				note += " (" + unknown + ")"
			}
			plan.steps = append(plan.steps, boundStep{kind: kind, it: it, model: model, why: note})
			continue
		}
		if !slices.Contains(blockedEngines, menuEngine(it)) {
			plan.steps = append(plan.steps, boundStep{kind: stepNote, it: it, why: menuEngine(it) + " cannot be blocked from reading this folder"})
			continue
		}
		model := it.launchModel
		if model == "" {
			model = it.model
		}
		// Outside the boundary its model is its own business: it is restarted on the model it is
		// on, or, when that is not known, with no model named (the engine's own default).
		note, ok := restartNote(it, model)
		kind := stepBlock
		if !ok {
			kind, note = stepStale, note+": left running, can read this folder until restarted"
		}
		plan.steps = append(plan.steps, boundStep{kind: kind, it: it, model: model, why: note})
	}
	return plan
}
