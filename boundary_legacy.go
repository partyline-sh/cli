package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// A strict old reader accepts no mode fields. Give it a snapshot of capable engines and the
// existing wildcard model rule. Keep the actual modes and their original lists in a companion
// file, bound to the declaration bytes and file write identity so an old writer or a manual edit cannot inherit
// stale any modes. Missing, damaged or stale metadata leaves ordinary list rules: it can narrow
// permissions (including requiring a named model), never widen them. Literal lists stay literal.
func legacyBoundaryRules(groups []boundaryGroup) []boundary {
	list := append([]boundary{}, flattenGroups(groups)...)
	for i := range list {
		b := &list[i]
		b.Engines, b.Models = legacyPolicyLists(b.EnginesMode, b.ModelsMode, b.Engines, b.Models)
		b.EnginesMode, b.ModelsMode, b.MCPMode = "", "", ""
	}
	return list
}

// Grouped declarations predate policy modes too. Project their rules without
// changing their folders, names or ids.
func legacyBoundaryGroups(groups []boundaryGroup) []boundaryGroup {
	out := append([]boundaryGroup{}, groups...)
	for i := range out {
		g := &out[i]
		g.Engines, g.Models = legacyPolicyLists(g.EnginesMode, g.ModelsMode, g.Engines, g.Models)
		g.EnginesMode, g.ModelsMode, g.MCPMode = "", "", ""
	}
	return out
}

func legacyPolicyLists(em, mm policyMode, engines, models []string) ([]string, []string) {
	if em == policyAny {
		engines = (boundary{EnginesMode: policyAny}).engineChoices()
	}
	if mm == policyAny {
		models = []string{"*"}
	}
	return engines, models
}

func boundaryModesPath() string { return filepath.Join(stateDir(), "boundaries.modes.json") }

type boundaryLegacyMode struct {
	Key              string     `json:"key"`
	Index            int        `json:"index"`
	EnginesMode      policyMode `json:"engines_mode,omitempty"`
	ModelsMode       policyMode `json:"models_mode,omitempty"`
	Engines          []string   `json:"engines"`
	Models           []string   `json:"models"`
	ProjectedEngines []string   `json:"projected_engines"`
}

type boundaryLegacyModes struct {
	Declaration string               `json:"declaration_sha256"`
	WriteID     string               `json:"write_id"`
	Previous    *boundaryLegacyModes `json:"previous,omitempty"`
	Modes       []boundaryLegacyMode `json:"modes"`
}

func boundaryDeclarationHash(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Written before the declaration, retaining its previous generation for concurrent readers.
// Replace existing metadata even when no any modes remain, so an identical list projection
// cannot reactivate an earlier any policy. MCP-any declarations carry their own modes.
func saveBoundaryModes(data []byte, groups []boundaryGroup, info os.FileInfo) error {
	meta := boundaryLegacyModes{Declaration: boundaryDeclarationHash(data), WriteID: boundaryWriteID(info)}
	// Keep the currently readable generation until the declaration rename completes.
	if raw, err := os.ReadFile(boundaryModesPath()); err == nil {
		var previous boundaryLegacyModes
		if strictJSON(raw, &previous) == nil {
			current, _ := os.Stat(boundariesPath())
			for candidate := &previous; candidate != nil; candidate = candidate.Previous {
				if candidate.WriteID != "" && candidate.WriteID == boundaryWriteID(current) {
					copy := *candidate
					copy.Previous = nil
					meta.Previous = &copy
					break
				}
			}
		}
	}
	if !boundaryHasMCPAny(groups) {
		for i, g := range groups {
			if g.EnginesMode == policyAny || g.ModelsMode == policyAny {
				meta.Modes = append(meta.Modes, boundaryLegacyMode{Key: g.key(), Index: i, EnginesMode: g.EnginesMode, ModelsMode: g.ModelsMode, Engines: g.Engines, Models: g.Models, ProjectedEngines: legacyBoundaryGroups([]boundaryGroup{g})[0].Engines})
			}
		}
	}
	if _, err := os.Stat(boundaryModesPath()); os.IsNotExist(err) && len(meta.Modes) == 0 {
		return nil // Pure legacy files need no companion.
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return relayPrivateFile(boundaryModesPath(), append(raw, '\n'))
}

func restoreBoundaryModes(data []byte, groups []boundaryGroup, info os.FileInfo) []boundaryGroup {
	raw, err := os.ReadFile(boundaryModesPath())
	var meta boundaryLegacyModes
	if err != nil || strictJSON(raw, &meta) != nil || boundaryHasMCPAny(groups) {
		return groups
	}
	for meta.Declaration != boundaryDeclarationHash(data) || meta.WriteID == "" || meta.WriteID != boundaryWriteID(info) {
		if meta.Previous == nil {
			return groups
		}
		meta = *meta.Previous
	}
	out := append([]boundaryGroup{}, groups...)
	seen := map[int]bool{}
	for _, m := range meta.Modes {
		if m.Index < 0 || m.Index >= len(out) || seen[m.Index] {
			return groups
		}
		seen[m.Index] = true
		g := &out[m.Index]
		if m.Key != g.key() {
			return groups
		}
		// Metadata may restore a mode only if its projection agrees with the
		// declaration. Explicit lists always come from the declaration.
		candidate := *g
		candidate.EnginesMode, candidate.ModelsMode = m.EnginesMode, m.ModelsMode
		if m.EnginesMode == policyAny {
			candidate.Engines = m.Engines
		} else if !slices.Equal(g.Engines, m.Engines) {
			return groups
		}
		if m.ModelsMode == policyAny {
			candidate.Models = m.Models
		} else if !slices.Equal(g.Models, m.Models) {
			return groups
		}
		projected := legacyBoundaryGroups([]boundaryGroup{candidate})[0]
		// Validate the snapshot saved by the writer, never today's capabilities.
		// Older companions lack this field and use the original check.
		if m.ProjectedEngines != nil {
			projected.Engines = m.ProjectedEngines
		}
		if !slices.Equal(projected.Engines, g.Engines) || !slices.Equal(projected.Models, g.Models) {
			return groups
		}
		*g = candidate
		if _, err := g.validate(); err != nil {
			return groups
		}
	}
	return out
}

// A rename preserves this identity; an old writer's replacement or in-place save
// changes it even if the declaration bytes are identical.
func boundaryWriteID(info os.FileInfo) string {
	if info == nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d", st.Dev, st.Ino, info.ModTime().UnixNano(), info.Size())
}
