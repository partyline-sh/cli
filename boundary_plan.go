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
	refuse string // why the chosen session cannot be put in the boundary; "" when it can
	folder string // the folder that joins
	steps  []boundStep
}

// boundaryAllowsRow says whether g allows a row as it runs now, and the model that decides it:
// the model it was started on, else the model its history names. A model that is not known
// cannot be shown to be allowed.
func boundaryAllowsRow(g boundaryGroup, it tmuxMenuItem) (model, why string) {
	engine := menuEngine(it)
	if !slices.Contains(g.Engines, engine) {
		return "", engine + " is not allowed in " + g.title()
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
	case model == "":
		return "", "its model is not known here, so it cannot be shown to be allowed in " + g.title()
	case !rules.allowsModel(model):
		return model, shortModel(model) + " is not on " + g.title() + "'s model list"
	}
	return model, ""
}

// boundaryPlanFor is what putting chosen in g does, given every open session and the folder that
// joins (the repository chosen works in). in says whether a session's folder will be in that
// folder once it has joined (boundaryJoinMember); an error leaves that session alone, said.
func boundaryPlanFor(chosen tmuxMenuItem, g boundaryGroup, folder string, rows []tmuxMenuItem, in func(dir string) (bool, error)) boundPlan {
	plan := boundPlan{folder: folder}
	if _, why := boundaryAllowsRow(g, chosen); why != "" {
		plan.refuse = why
		return plan
	}
	ordered := []tmuxMenuItem{chosen}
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
			model, why := boundaryAllowsRow(g, it)
			if why != "" {
				plan.steps = append(plan.steps, boundStep{kind: stepClose, it: it, why: why})
				continue
			}
			note, ok := restartNote(it, model)
			kind := stepRestart
			if !ok {
				kind, note = stepKeep, note+": left running, under the boundary's rules from its next start"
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
		note, ok := restartNote(it, "")
		kind := stepBlock
		if !ok {
			kind, note = stepStale, note+": left running, can read this folder until restarted"
		}
		plan.steps = append(plan.steps, boundStep{kind: kind, it: it, model: model, why: note})
	}
	return plan
}
