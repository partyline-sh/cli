package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The fields accepted by the strict reader before policy modes and folder groups existed.
type oldBoundaryFile struct {
	Boundaries []struct {
		ID           string   `json:"id,omitempty"`
		Path         string   `json:"path"`
		Label        string   `json:"label,omitempty"`
		Engines      []string `json:"engines"`
		Models       []string `json:"models"`
		DefaultModel string   `json:"default_model,omitempty"`
		MCP          []string `json:"mcp,omitempty"`
	} `json:"boundaries"`
}

func TestBoundaryDefaultAddOldReader(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "workspace")
	out, errText := runBoundary("", "add", dir)
	if errText != "" {
		t.Fatal(out, errText)
	}
	var old oldBoundaryFile
	if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "refuse every launch") {
		t.Fatal(out)
	}
	if len(old.Boundaries) != 1 {
		t.Fatal(old)
	}
	b := old.Boundaries[0]
	if b.Path != dir || b.Label != "workspace" || !reflect.DeepEqual(b.Engines, []string{"claude", "codex"}) || !reflect.DeepEqual(b.Models, []string{"*"}) || b.DefaultModel != "" || len(b.MCP) != 0 {
		t.Fatalf("old reader: %+v", b)
	}
	g := loadBoundaries().groups[0]
	wantHash := g.rulesHash()
	if g.EnginesMode != policyAny || g.ModelsMode != policyAny || len(g.Engines) != 0 || len(g.Models) != 0 {
		t.Fatalf("new reader: %+v", g)
	}
	if _, err := runBoundary("", "edit", dir, "--name", "renamed"); err != "" {
		t.Fatal(err)
	}
	if got := loadBoundaries().groups[0]; got.rulesHash() != wantHash {
		t.Fatalf("unrelated save changed rules: %+v", got)
	}
	if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
		t.Fatal(err)
	}
}

func TestBoundaryLegacyModesNeverReviveLists(t *testing.T) {
	for _, change := range []string{"missing", "damaged", "old-writer", "same-projection"} {
		t.Run(change, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			dir := realDir(t, t.TempDir(), "workspace")
			if _, err := runBoundary("", "add", dir); err != "" {
				t.Fatal(err)
			}
			if b, err := boundaryForCached(dir); err != nil || b == nil || b.ModelsMode != policyAny {
				t.Fatalf("initial cached rule: %+v, %v", b, err)
			}
			switch change {
			case "missing":
				if err := os.Remove(boundaryModesPath()); err != nil {
					t.Fatal(err)
				}
			case "damaged":
				writeFixture(t, boundaryModesPath(), "{")
			case "old-writer":
				var old oldBoundaryFile
				if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
					t.Fatal(err)
				}
				old.Boundaries[0].Models = []string{}
				updated, err := json.MarshalIndent(old, "", "  ")
				if err != nil {
					t.Fatal(err)
				}
				writeFixture(t, boundariesPath(), string(updated))
			case "same-projection":
				if _, err := runBoundary("", "edit", dir, "--engines", "claude,codex", "--models", "*"); err != "" {
					t.Fatal(err)
				}
			}
			if b, err := boundaryForCached(dir); err != nil || b == nil || b.ModelsMode == policyAny {
				t.Fatalf("mode change did not invalidate cached rule: %+v, %v", b, err)
			}
			set := loadBoundaries()
			if set.broken != nil || len(set.groups) != 1 {
				t.Fatalf("%+v", set)
			}
			if g := set.groups[0]; g.EnginesMode == policyAny || g.ModelsMode == policyAny {
				t.Fatalf("stale metadata widened lists: %+v", g)
			}
			if change == "old-writer" && len(set.groups[0].Models) != 0 {
				t.Fatal("old writer's empty list was lost")
			}
			sp := Spec{Dir: dir, Argv: []string{"claude"}}
			if err := boundaryAllowsLaunch(&sp); err == nil {
				t.Fatal("list policy allowed unnamed model")
			}
		})
	}
}

func TestBoundaryLegacyModesAlongsideLiteralLists(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "defaults")
	if _, err := runBoundary("", "add", dir); err != "" {
		t.Fatal(err)
	}
	for _, literal := range []string{"any", "ANY"} {
		folder := realDir(t, t.TempDir(), literal)
		if _, err := runBoundary("", "add", folder, "--engines", "claude", "--models", "list:"+literal, "--mcp", "list:"+literal); err != "" {
			t.Fatal(err)
		}
	}
	if _, err := runBoundary("", "edit", dir, "--name", "renamed"); err != "" {
		t.Fatal(err)
	}
	set := loadBoundaries()
	if set.broken != nil || len(set.groups) != 3 {
		t.Fatalf("%+v", set)
	}
	if g := set.groups[0]; g.ModelsMode != policyAny || g.EnginesMode != policyAny {
		t.Fatal(g)
	}
	for i, literal := range []string{"any", "ANY"} {
		g := set.groups[i+1]
		if g.ModelsMode == policyAny || g.MCPMode == policyAny || !reflect.DeepEqual(g.Models, []string{literal}) || !reflect.DeepEqual(g.MCP, []string{literal}) {
			t.Fatalf("literal %s: %+v", literal, g)
		}
	}
	var old oldBoundaryFile
	if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
		t.Fatal(err)
	}
}
