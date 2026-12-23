package main

import (
	"fmt"
	"net/http"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// The form asks the shared model rule implementation, rather than matching patterns in JS.
func boundaryWebPicker(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		Rules     bwRules  `json:"rules"`
		Engines   []string `json:"engines"`
		Candidate string   `json:"candidate"`
		Prefix    bool     `json:"prefix"`
	}
	if !bwRead(w, r, &ask) {
		return
	}
	if _, err := ask.Rules.flags(); err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	engines, err := bwPickerEngines(ask.Engines)
	if err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	acts := boundaryWebActs()
	var listed []string
	covered := map[string]string{}
	for _, engine := range engines {
		for _, m := range bwListModels(acts, engine) {
			listed = append(listed, m)
			for _, pattern := range ask.Rules.Models {
				if strings.Contains(pattern, "*") && modelPatternMatches(pattern, m) {
					covered[m] = pattern
					break
				}
			}
		}
	}
	rules := boundary{ModelsMode: ask.Rules.ModelsMode, Models: ask.Rules.Models, DefaultModel: ask.Rules.DefaultModel}
	valid := eng.IsModelID(ask.Candidate) && !strings.Contains(ask.Candidate, "*") && len(ask.Candidate) <= 200
	pattern := ask.Candidate
	if ask.Prefix {
		pattern += "*"
	}
	if checkModelPattern(pattern) != nil {
		valid = false
	}
	name := ""
	if len(ask.Rules.Folders) > 0 {
		name = boundaryFolderName(boundaryWebActs().groups(), strings.TrimRight(ask.Rules.Folders[0], "/"))
	}
	bwJSON(w, http.StatusOK, map[string]any{"covered": covered, "name": name, "valid": valid, "value": pattern, "defaults": orEmpty(boundaryOffers(rules, "", listed))})
}

// Validate the whole selection before listing; each engine's catalog is processed once.
func bwPickerEngines(input []string) ([]string, error) {
	if len(input) > 32 {
		return nil, fmt.Errorf("too many engines")
	}
	seen := make(map[string]bool)
	var engines []string
	for _, engine := range input {
		if err := bwEngine(engine); err != nil {
			return nil, err
		}
		if !seen[engine] {
			engines = append(engines, engine)
			seen[engine] = true
		}
	}
	return engines, nil
}

func boundaryWebRepair(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		B    string `json:"b"`
		Rule string `json:"rule"`
	}
	if !bwRead(w, r, &ask) {
		return
	}
	acts := boundaryWebActs()
	g, err := bwGroup(acts, ask.B)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	if ask.Rule != "engines" && ask.Rule != "models" {
		bwRefuse(w, http.StatusBadRequest, "choose the empty engines or models rule")
		return
	}
	empty := ask.Rule == "engines" && g.EnginesMode != policyAny && len(g.Engines) == 0 || ask.Rule == "models" && g.ModelsMode != policyAny && len(g.Models) == 0
	if !empty {
		bwRefuse(w, http.StatusConflict, ask.Rule+" rule is no longer empty; reload the boundary")
		return
	}
	note, err := acts.repair(g, ask.Rule)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	bwJSON(w, http.StatusOK, map[string]any{"note": note})
}
