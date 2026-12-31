package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	eng "partyline.sh/partyline/internal/engine"
)

func TestBoundaryPolicyDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "workspace")
	if _, err := runBoundary("", "add", dir); err != "" {
		t.Fatal(err)
	}
	set := loadBoundaries()
	if set.broken != nil || len(set.groups) != 1 {
		t.Fatalf("%+v", set)
	}
	g := set.groups[0]
	if g.Name != filepath.Base(dir) || g.EnginesMode != policyAny || g.ModelsMode != policyAny || g.MCPMode == policyAny || len(g.MCP) != 0 {
		t.Fatalf("%+v", g)
	}
	if info := boundaryInfoOf(g, nil, nil); info.Status != boundaryOK || len(info.UnavailableEngines) == 0 {
		t.Fatalf("%+v", info)
	}
	out, err := runBoundary("", "show", g.Name, "--json")
	var info boundaryInfo
	if err != "" || json.Unmarshal([]byte(out), &info) != nil || info.Status != boundaryOK || info.EnginesMode != policyAny || info.ModelsMode != policyAny || info.MCPMode != policyList || !reflect.DeepEqual(info.Engines, []string{"claude", "codex"}) {
		t.Fatal(out, err)
	}
	for _, name := range []string{"opencode", "gemini"} {
		if info.UnavailableEngines[name] == "" {
			t.Fatalf("missing refusal for %s", name)
		}
	}
	for _, engine := range []string{"claude", "codex"} {
		sp := Spec{Dir: dir, Argv: []string{engine}}
		if err := boundaryAllowsLaunch(&sp); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(sp.Argv, []string{engine}) {
			t.Fatalf("default inserted: %v", sp.Argv)
		}
	}
	if _, err := runBoundary("", "new", "empty-folder-set"); err != "" {
		t.Fatal(err)
	}
	g = loadBoundaries().groups[1]
	if g.Name != "empty-folder-set" || len(g.Folders) != 0 || g.ModelsMode != policyAny || g.EnginesMode != policyAny {
		t.Fatalf("%+v", g)
	}
	if _, err := runBoundary("", "edit", dir, "--models", "x/*"); err != "" {
		t.Fatal(err)
	}
	sp := Spec{Dir: dir, Argv: []string{"claude"}}
	if err := boundaryAllowsLaunch(&sp); err == nil {
		t.Fatal("restricted list allowed unnamed model")
	}
	if _, err := runBoundary("", "edit", dir, "--default-model", "x/one"); err != "" {
		t.Fatal(err)
	}
	if err := boundaryAllowsLaunch(&sp); err != nil {
		t.Fatal(err)
	}
	if m, ok := eng.ArgvModelIn(dir, "claude", sp.Argv); !ok || m != "x/one" {
		t.Fatalf("%v", sp.Argv)
	}
	before := loadBoundaries().groups[0].rulesHash()
	if _, err := runBoundary("", "add", realDir(t, t.TempDir(), "second"), "--to", "workspace"); err != "" {
		t.Fatal(err)
	}
	if loadBoundaries().groups[0].rulesHash() != before {
		t.Fatal("joining changed rules")
	}
}

func TestBoundaryPolicyLiteralRoundTrips(t *testing.T) {
	for _, literal := range []string{"any", "ANY"} {
		t.Run(literal, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			dir := realDir(t, t.TempDir(), "folder")
			g := boundaryGroup{Name: "literal", Engines: []string{"claude"}, Models: []string{literal}, MCP: []string{literal}, Folders: []boundaryFolder{{Path: dir}}}
			if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
				t.Fatal(err)
			}
			// The exact old reader's fields: unknown mode fields would refuse this file.
			var old struct {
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
			if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
				t.Fatal(err)
			}
			for _, via := range []string{"cli", "web", "menu"} {
				g = loadBoundaries().groups[0]
				flags := map[string]string{"--name": "renamed"}
				if via == "web" {
					var err error
					flags, err = (&bwRules{Engines: g.Engines, Models: g.Models, MCP: g.MCP}).flags()
					if err != nil {
						t.Fatal(err)
					}
				}
				if via == "menu" {
					flags = map[string]string{"--models": policyFlag(g.ModelsMode, g.Models), "--mcp": mcpPolicyFlag(g.MCPMode, g.MCP)}
				}
				if err := boundaryEdit(dir, flags, &strings.Builder{}); err != nil {
					t.Fatal(err)
				}
				got := loadBoundaries().groups[0]
				if got.ModelsMode == policyAny || got.MCPMode == policyAny || !reflect.DeepEqual(got.Models, []string{literal}) || !reflect.DeepEqual(got.MCP, []string{literal}) {
					t.Fatalf("%s: %+v", via, got)
				}
			}
		})
	}
	for _, raw := range []string{"any", "ANY", "Any"} {
		mode, list := parsePolicy(raw)
		if mode != policyAny || len(list) != 0 {
			t.Fatal(raw, mode, list)
		}
	}
	mode, list := parsePolicy("list:any,foo")
	if mode == policyAny || !reflect.DeepEqual(list, []string{"any", "foo"}) {
		t.Fatal(mode, list)
	}
	b, err := (boundary{}).applyMCP(map[string]string{"--mcp": "none"})
	if err != nil || b.MCPMode == policyAny || len(b.MCP) != 0 {
		t.Fatal(b, err)
	}
}

func TestBoundaryPolicyMCPAny(t *testing.T) {
	work, outside := mcpFixture(t)
	unrestricted := boundary{Path: outside, Engines: []string{"claude", "codex"}, Models: []string{"*"}, MCPMode: policyAny}
	declareBoundaries(t, unrestricted)
	sp := Spec{Dir: outside, Argv: []string{"claude"}}
	l, err := mcpLimitFor(sp, sp.Argv)
	if err != nil || !l.mayUse("kanban-work") {
		t.Fatal(l, err)
	}
	// Its servers remain available outside too: the boundary claims nothing.
	sp.Dir = work
	l, err = mcpLimitFor(sp, sp.Argv)
	if err != nil || !l.mayUse("kanban-work") {
		t.Fatal(l, err)
	}
	claim := boundary{Path: work, Engines: []string{"claude"}, Models: []string{"*"}, MCP: []string{"kanban-work"}}
	declareBoundaries(t, unrestricted, claim)
	sp.Dir = outside
	l, err = mcpLimitFor(sp, sp.Argv)
	if err != nil {
		t.Fatal(err)
	}
	if l.mayUse("kanban-work") || l.mayUse("board-copy") || !l.mayUse("docs") {
		t.Fatalf("claims/aliases: %+v", l)
	}
	sp.Source = work
	l, err = mcpLimitFor(sp, sp.Argv)
	if err != nil || !l.inside || !l.mayUse("kanban-work") || l.mayUse("docs") {
		t.Fatal(l, err)
	}
	// Default MCP still allows only Partyline, using the original inside limit.
	unrestricted.MCPMode = ""
	declareBoundaries(t, unrestricted)
	sp.Source = ""
	l, err = mcpLimitFor(sp, sp.Argv)
	if err != nil || !l.inside || l.mayUse("docs") {
		t.Fatal(l, err)
	}
}

func TestBoundaryPolicyHashAndRepair(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "folder")
	g := boundaryGroup{Name: "blocked", Engines: []string{}, Models: []string{}, Folders: []boundaryFolder{{Path: dir}}}
	if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"engines", "models"} {
		out, err := runBoundary("", "show", "blocked")
		if err != "" {
			t.Fatal(err)
		}
		cmd := boundaryFixCommand(g)
		if !strings.Contains(out, cmd) || !strings.HasSuffix(cmd, "--"+rule+" any") {
			t.Fatal(out, cmd)
		}
		// This fixture uses shell-safe paths, so execute the printed argv directly.
		if _, err := runBoundary("", strings.Fields(strings.TrimPrefix(cmd, "ptln boundary "))...); err != "" {
			t.Fatal(err)
		}
		g = loadBoundaries().groups[0]
	}
	a := g
	g.MCPMode = policyAny
	if a.rulesHash() == g.rulesHash() {
		t.Fatal("MCP mode missing from hash")
	}
	it := fixItems()[0]
	it.rulesTag = a.rulesHash()
	it.bound = boundaryMark{in: true, path: dir, group: g.key()}
	if info := boundaryInfoOf(g, []tmuxMenuItem{it}, nil); info.ToRestart != 1 || info.Sessions[0].Rules != rulesApply {
		t.Fatalf("mode switch not marked for restart: %+v", info)
	}

	if rulesState(it, g) != rulesApply {
		t.Fatal("mode switch did not require restart")
	}
	p := boundaryRestartPlan(a, []tmuxMenuItem{it})
	if p.view(a, nil).ID == p.view(g, nil).ID {
		t.Fatal("mode switch reused plan id")
	}
	var note strings.Builder
	boundaryFormNote([]boundaryGroup{{Folders: []boundaryFolder{{Path: dir}}}}, []boundaryGroup{g}, &note)
	if !strings.Contains(note.String(), "refuse every launch until upgraded") {
		t.Fatal(note.String())
	}
	note.Reset()
	boundaryFormNote([]boundaryGroup{g}, []boundaryGroup{g}, &note)
	if note.Len() != 0 {
		t.Fatal("warned again")
	}
}

func TestBoundaryPolicyStartPaths(t *testing.T) {
	for _, def := range []string{"", "x/one"} {
		for _, engine := range []string{"claude", "codex"} {
			t.Run(engine+def, func(t *testing.T) {
				x := newBWFix(t)
				bin := t.TempDir()
				writeFixture(t, filepath.Join(bin, engine), "#!/bin/sh\nexit 1\n")
				if err := os.Chmod(filepath.Join(bin, engine), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
				dir := realDir(t, x.home, "launch")
				g := boundaryGroup{Name: "start", EnginesMode: policyAny, ModelsMode: policyAny, DefaultModel: def, Folders: []boundaryFolder{{Path: dir}}}
				declareBoundaries(t, g.rules(g.Folders[0]))
				x.f.groups = []boundaryGroup{g}
				offers := startModels(g, engine, nil)
				if len(offers) != 1 || offers[0] != def {
					t.Fatalf("offers: %v", offers)
				}
				if label := startModelLabel(g, offers[0]); def == "" && label != "engine's own default" || def != "" && !strings.Contains(label, "boundary default") {
					t.Fatal(label)
				}
				var launched []string
				captures := 0
				previous := boundaryMerge
				t.Cleanup(func() { boundaryMerge = previous })
				boundaryMerge = func(specs []Spec) (string, error) {
					if len(specs) != 1 {
						t.Fatal(specs)
					}
					sp := specs[0]
					if err := boundaryAllowsLaunch(&sp); err != nil {
						return "", err
					}
					launched = sp.Argv
					captures++
					return "%test", nil
				}
				launch := func(dir, engine, model string) error {
					_, err := boundaryLaunch(dir, engine, model)
					return err
				}
				check := func() {
					t.Helper()
					if len(launched) == 0 {
						t.Fatal("no launch captured")
					}
					m, named := eng.ArgvModelIn(dir, engine, launched)
					if def == "" && named || def != "" && (!named || m != def) {
						t.Fatalf("final args: %v", launched)
					}
				}
				x.acts.models = func(string) []string { return nil }
				codeModels, modelView := x.get("/api/boundaries/models?b=" + g.key() + "&engine=" + engine)
				if codeModels != http.StatusOK {
					t.Fatal(codeModels, modelView)
				}
				if got := modelView["offers"].([]any); len(got) != 1 || got[0] != def {
					t.Fatal(modelView)
				}
				x.acts.launch = launch
				code, v := x.post("/api/boundaries/start", map[string]any{"b": g.key(), "folder": dir, "engine": engine, "model": offers[0]})
				if code != http.StatusOK {
					t.Fatal(code, v)
				}
				check()
				if captures != 1 {
					t.Fatal(captures)
				}
				launched = nil
				m, _ := boundMenu(t, 120, 38, "%1", []boundaryGroup{g})
				m.bui.groups = []boundaryGroup{g}
				m.bui.group = g.key()
				m.act.bound.start = func(dir, engine, model string) error { return launch(dir, engine, model) }
				m, _ = m.openNew(bsNone)
				m.bui.start.engine = slices.Index(g.engineChoices(), engine)
				updated, _ := m.newKey(tea.KeyPressMsg{Code: tea.KeyEnter})
				m = updated.(menuModel)
				if m.after == nil {
					t.Fatal("menu did not launch")
				}
				if err := m.after(); err != nil {
					t.Fatal(err)
				}
				check()
				if captures != 2 {
					t.Fatal(captures)
				}
			})
		}
	}
}

func TestBoundaryPolicyMCPUpgradeNoteAndNamedRepair(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "folder")
	g := boundaryGroup{Name: "rules", Engines: []string{"claude"}, Models: []string{"*"}, Folders: []boundaryFolder{{Path: dir}}}
	if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
		t.Fatal(err)
	}
	out, err := runBoundary("", "edit", dir, "--mcp", "any")
	if err != "" || strings.Count(out, "refuse every launch until upgraded") != 1 {
		t.Fatal(out, err)
	}
	raw := mustRead(t, boundariesPath())
	if !strings.Contains(raw, `"folders"`) || !strings.Contains(raw, `"mcp_mode": "any"`) {
		t.Fatal(raw)
	}
	if got := loadBoundaries().groups[0]; got.MCPMode != policyAny || got.EnginesMode == policyAny || got.ModelsMode == policyAny {
		t.Fatal(got)
	}
	out, err = runBoundary("", "edit", dir, "--name", "renamed")
	if err != "" || strings.Contains(out, "refuse every launch") {
		t.Fatal(out, err)
	}
	g = boundaryGroup{Name: "unattached", Engines: []string{"claude"}, Models: []string{}}
	if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
		t.Fatal(err)
	}
	out, err = runBoundary("", "show", "unattached")
	cmd := boundaryFixCommand(g)
	if err != "" || cmd != "ptln boundary edit --boundary unattached --models any" || !strings.Contains(out, cmd) {
		t.Fatal(out, err, cmd)
	}
	if _, err := runBoundary("", strings.Fields(strings.TrimPrefix(cmd, "ptln boundary "))...); err != "" {
		t.Fatal(err)
	}
	if got := loadBoundaries().groups[0]; got.ModelsMode != policyAny || !reflect.DeepEqual(got.Engines, g.Engines) {
		t.Fatal(got)
	}
	// The shared one-step action also names which rule it repaired.
	g.ModelsMode = ""
	acts := &boundaryActs{repair: func(_ boundaryGroup, rule string) (string, error) {
		if rule != "models" {
			t.Fatal(rule)
		}
		return "saved", nil
	}}
	if msg, err := boundaryRepairEmpty(acts, g); err != nil || !strings.Contains(msg, "empty models rule") {
		t.Fatal(msg, err)
	}
}

func TestBoundaryPolicyLegacyFingerprint(t *testing.T) {
	b := boundary{Engines: []string{"claude"}, Models: []string{"*"}}
	if got := rulesHash(b); got != "1ff9454082c9" {
		t.Fatal(got)
	}
	b.EnginesMode, b.ModelsMode, b.MCPMode = policyList, policyList, policyList
	if got := rulesHash(b); got != "1ff9454082c9" {
		t.Fatal(got)
	}
}
