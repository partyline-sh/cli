package main

import (
	"fmt"
	"path/filepath"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// A data boundary is a set of repositories (folders) where only the listed engines and models may
// be started. It is declared in ~/.partyline/boundaries.json, never in the repository, so nothing a
// session writes in the repository can change it. A boundary is a name, its rules and its folders
// (boundary_group.go); this type is ONE folder with its boundary's rules, the unit membership and
// every launch check work on. Membership is boundaryFor (boundary_member.go); the file and
// its states are boundary_store.go; the commands are boundary_cmd.go.
//
// There is no override: to do something a boundary refuses, edit or remove the boundary.

type boundary struct {
	EnginesMode  policyMode `json:"engines_mode,omitempty"`
	ModelsMode   policyMode `json:"models_mode,omitempty"`
	MCPMode      policyMode `json:"mcp_mode,omitempty"`
	ID           string     `json:"id,omitempty"`            // also in the repository's marker (boundary_repo.go)
	Path         string     `json:"path"`                    // the repository (or plain directory), resolved
	Label        string     `json:"label,omitempty"`         // shown beside the path
	Engines      []string   `json:"engines"`                 // engine names; none listed means none may start
	Models       []string   `json:"models"`                  // patterns for the FULL model id, provider included
	DefaultModel string     `json:"default_model,omitempty"` // the model a session starts on when none is named
	MCP          []string   `json:"mcp,omitempty"`           // MCP servers its sessions may use, by name (boundary_mcp.go)
	// Group is the boundary this folder was read from (boundaryGroup.key); never written. A
	// folder written with none becomes a boundary of its own.
	Group string `json:"-"`
}

// allowsEngine is the whole engine rule: the engine's name is in the list.
func (b boundary) allowsEngine(name string) bool {
	if b.EnginesMode == policyAny {
		return boundaryEngineReason(name) == ""
	}
	for _, e := range b.Engines {
		if e == name {
			return true
		}
	}
	return false
}

// allowsModel is the whole model rule: the full id matches one of the patterns.
func (b *boundary) allowsModel(id string) bool {
	if b.ModelsMode == policyAny {
		return true
	}
	for _, p := range b.Models {
		if modelPatternMatches(p, id) {
			return true
		}
	}
	return false
}

// modelPatternMatches matches the WHOLE id against pattern. `*` stands for any run of characters,
// `/` included, and is the only special character: `[` and `]` are ordinary, because model ids
// such as "sonnet[1m]" contain them. Matching is case-sensitive, as the engines' own ids are.
// So `acme/secure` matches only that id, and `acme/secure*` also matches `acme/secure-large`.
func modelPatternMatches(pattern, id string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == id
	}
	first, last := parts[0], parts[len(parts)-1]
	if len(id) < len(first)+len(last) || !strings.HasPrefix(id, first) || !strings.HasSuffix(id, last) {
		return false
	}
	rest := id[len(first) : len(id)-len(last)]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, mid)
		if i < 0 {
			return false
		}
		rest = rest[i+len(mid):]
	}
	return true
}

// checkModelPattern refuses a pattern that could never match a model id.
func checkModelPattern(p string) error {
	if p == "" {
		return fmt.Errorf("a model pattern is empty")
	}
	// Check characters separately from length: the validation prefix is not part of the pattern.
	badChar := strings.ContainsFunc(p, func(r rune) bool { return r != '*' && !eng.IsModelID("a"+string(r)) })
	if badChar || len(p) > eng.ModelIDMax {
		return fmt.Errorf("%q is not a model pattern: a pattern is a model id (ASCII letters, digits and . _ : / @ + = - [ ]) in which * stands for any run of characters", p)
	}
	return nil
}

// validate refuses a boundary that cannot mean what it says. The value it names is how the
// reader of a boundaries file finds the line.
func (b boundary) validate() (value string, err error) {
	for _, mode := range []policyMode{b.EnginesMode, b.ModelsMode, b.MCPMode} {
		if mode != "" && mode != policyList && mode != policyAny {
			return string(mode), fmt.Errorf("unknown policy mode %q", mode)
		}
	}
	if !filepath.IsAbs(b.Path) {
		return b.Path, fmt.Errorf("path %q is not an absolute path", b.Path)
	}
	if b.ID != "" && !boundaryID.MatchString(b.ID) {
		return b.ID, fmt.Errorf("id %q is not a boundary id (32 hex digits)", b.ID)
	}
	for _, e := range b.Engines {
		if !eng.Valid(e) {
			return e, fmt.Errorf("%q is not an engine partyline knows (known: %s)", e, strings.Join(eng.Names(), ", "))
		}
	}
	for _, p := range b.Models {
		if err := checkModelPattern(p); err != nil {
			return p, err
		}
	}
	for _, name := range b.MCP {
		if err := checkMCPName(name); err != nil {
			return name, err
		}
	}
	if b.DefaultModel == "" {
		return "", nil
	}
	if !eng.IsModelID(b.DefaultModel) {
		return b.DefaultModel, fmt.Errorf("default_model %q is not a model id", b.DefaultModel)
	}
	if !b.allowsModel(b.DefaultModel) {
		return b.DefaultModel, fmt.Errorf("default_model %q matches none of the boundary's model patterns (%s)", b.DefaultModel, noneOr(b.Models))
	}
	return "", nil
}

func noneOr(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

// describe is the boundary as `ptln boundary ls` and `check` print it.
func (b boundary) describe() string {
	head := b.Path
	if b.Label != "" {
		head += "  (" + b.Label + ")"
	}
	engines, models, def := noneOr(b.Engines), noneOr(b.Models), b.DefaultModel
	if b.EnginesMode == policyAny {
		engines = "any engine (boundary-capable only)"
		for _, name := range sortedMapKeys(boundaryUnavailableEngines()) {
			engines += "\n  unavailable    " + name + ": " + boundaryEngineReason(name)
		}
	} else if len(b.Engines) == 0 {
		engines = "none: no engine may start here"
	}
	if b.ModelsMode == policyAny {
		models = "any model"
	} else if len(b.Models) == 0 {
		models = "none: no model is allowed here"
	}
	if def == "" {
		def = defaultModelLabel(b.ModelsMode)
	}
	return head + "\n  engines        " + engines + "\n  models         " + models + "\n  default model  " + def + "\n  mcp servers    " + b.describeMCP() + "\n"
}
