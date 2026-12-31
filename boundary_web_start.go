package main

import (
	"errors"
	"net/http"
	"slices"
)

// A new session in a boundary from the page: in one of its folders, on an engine it allows and a
// model it offers (startModels, as the menu's new-session screen offers them), started the way
// `ptln new` starts one (boundaryLaunch), where the launch check asks the boundary again. A
// refusal comes back with its way out: what the boundary allows, and the engine to start instead
// (refusedInstead, as the menu's refused line offers it). Nothing is focused or brought forward.

type bwStartAsk struct {
	B      string `json:"b"`
	Folder string `json:"folder"`
	Engine string `json:"engine"`
	Model  string `json:"model"`
}

func boundaryWebStart(w http.ResponseWriter, r *http.Request) {
	var ask bwStartAsk
	if !bwRead(w, r, &ask) {
		return
	}
	if err := bwEngine(ask.Engine); err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	acts := boundaryWebActs()
	g, err := bwGroup(acts, ask.B)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	if !slices.ContainsFunc(g.Folders, func(f boundaryFolder) bool { return f.Path == ask.Folder }) {
		bwRefuse(w, http.StatusBadRequest, "not started: the folder is not one of "+g.title()+"'s")
		return
	}
	if !g.rules(boundaryFolder{}).allowsEngine(ask.Engine) {
		bwRefuse(w, http.StatusConflict, "not started: "+ask.Engine+" is not allowed in "+g.title())
		return
	}
	model := ask.Model
	if ask.Engine == "opencode" {
		model = "" // opencode starts on the model its opencode.json names (startOpencodeModel)
	} else {
		var listed []string
		if !slices.Contains(startModels(g, ask.Engine, nil), model) {
			listed = bwListModels(acts, ask.Engine)
		}
		if !slices.Contains(startModels(g, ask.Engine, listed), model) {
			bwRefuse(w, http.StatusConflict, "not started: "+g.title()+" does not offer "+model+" on "+ask.Engine)
			return
		}
	}
	if acts.launch == nil {
		bwRefuse(w, http.StatusInternalServerError, "not started: starting a session is not available here")
		return
	}
	if err := acts.launch(ask.Folder, ask.Engine, model); err != nil {
		out := map[string]any{"error": "not started: " + err.Error()}
		var refusal *boundaryRefusal
		if errors.As(err, &refusal) {
			out["refused"] = map[string]any{"rule": refusal.rule, "instead": refusedInstead(g, ask.Engine),
				"engines": orEmpty(g.engineChoices()), "engines_mode": modeOf(g.EnginesMode), "models_mode": modeOf(g.ModelsMode), "models": orEmpty(g.Models), "boundary": g.title(), "b": g.key()}
		}
		bwJSON(w, http.StatusConflict, out)
		return
	}
	bwJSON(w, http.StatusOK, map[string]any{"done": true, "note": "Started " + ask.Engine + " in " + tildeHome(ask.Folder) + "."})
}
