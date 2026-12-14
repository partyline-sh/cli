package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The strict grouped reader before modes existed (including its flat fields).
type oldGroupedBoundaryFile struct {
	Boundaries []struct {
		ID           string           `json:"id,omitempty"`
		Path         string           `json:"path,omitempty"`
		Label        string           `json:"label,omitempty"`
		Name         string           `json:"name,omitempty"`
		Engines      []string         `json:"engines"`
		Models       []string         `json:"models"`
		DefaultModel string           `json:"default_model,omitempty"`
		MCP          []string         `json:"mcp,omitempty"`
		Folders      []boundaryFolder `json:"folders,omitempty"`
	} `json:"boundaries"`
}

func TestBoundaryGroupedDefaultOldReader(t *testing.T) {
	for _, folderCount := range []int{0, 2} {
		t.Run(string(rune('0'+folderCount)), func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			g := boundaryGroup{Name: "existing", Engines: []string{"claude"}, Models: []string{"literal"}}
			for i := 0; i < folderCount; i++ {
				g.Folders = append(g.Folders, boundaryFolder{Path: realDir(t, t.TempDir(), "folder")})
			}
			if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
				t.Fatal(err)
			}
			dir := realDir(t, t.TempDir(), "defaults")
			if out, err := runBoundary("", "add", dir); err != "" {
				t.Fatal(out, err)
			}
			var old oldGroupedBoundaryFile
			if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
				t.Fatal(err)
			}
			if len(old.Boundaries) != 2 || !slices.Equal(old.Boundaries[1].Engines, (boundary{EnginesMode: policyAny}).engineChoices()) || !slices.Equal(old.Boundaries[1].Models, []string{"*"}) {
				t.Fatal(old)
			}
			gs := loadBoundaries().groups
			if len(gs) != 2 || gs[1].EnginesMode != policyAny || gs[1].ModelsMode != policyAny || !reflect.DeepEqual(gs[0], g.tidy()) {
				t.Fatal(gs)
			}
		})
	}
}

func TestBoundaryModesSurviveCapabilityChange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "workspace")
	if _, err := runBoundary("", "add", dir); err != "" {
		t.Fatal(err)
	}
	// Simulate an older binary whose capable engine snapshot was different.
	var old oldBoundaryFile
	if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
		t.Fatal(err)
	}
	old.Boundaries[0].Engines = []string{"codex"}
	data, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, boundariesPath(), string(data))
	var meta boundaryLegacyModes
	if err := json.Unmarshal([]byte(mustRead(t, boundaryModesPath())), &meta); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(boundariesPath())
	if err != nil {
		t.Fatal(err)
	}
	meta.Declaration, meta.WriteID = boundaryDeclarationHash(data), boundaryWriteID(info)
	meta.Modes[0].ProjectedEngines = []string{"codex"}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, boundaryModesPath(), string(raw))
	g := loadBoundaries().groups[0]
	if g.EnginesMode != policyAny || g.ModelsMode != policyAny || !slices.Equal(g.engineChoices(), (boundary{EnginesMode: policyAny}).engineChoices()) {
		t.Fatal(g)
	}
	sp := Spec{Dir: dir, Argv: []string{"claude"}}
	if err := boundaryAllowsLaunch(&sp); err != nil {
		t.Fatal(err)
	}
}

func TestBoundaryMCPAgentClaimsRestart(t *testing.T) {
	for _, source := range []string{"flag", "file"} {
		t.Run(source, func(t *testing.T) {
			work, member := mcpFixture(t)
			any := boundary{Path: member, EnginesMode: policyAny, ModelsMode: policyAny, MCPMode: policyAny}
			claim := boundary{Path: work, EnginesMode: policyAny, ModelsMode: policyAny, MCPMode: policyAny}
			declareBoundaries(t, any, claim)
			argv := []string{"claude"}
			if source == "flag" {
				argv = append(argv, "--agents", `{"helper":{"mcpServers":{"inline":{"command":"private-server"}}}}`)
			} else {
				writeFixture(t, filepath.Join(member, ".claude", "agents", "helper.md"), "---\nmcpServers:\n  inline:\n    command: private-server\n---\n")
			}
			sp := Spec{Dir: member, Argv: argv}
			_, tag, err := withMCPLimit(sp, argv)
			if err != nil {
				t.Fatal(err)
			}
			running := runningSession{spec: sp, mcp: tag}
			if why := running.mcpCoverage(); why != "" {
				t.Fatal(why)
			}
			claim.MCPMode = ""
			claim.MCP = []string{"inline"}
			declareBoundaries(t, any, claim)
			if why := running.mcpCoverage(); why == "" {
				t.Fatal("agent definition missed restart")
			}
			if _, _, err := withMCPLimit(sp, argv); err == nil {
				t.Fatal("agent definition accepted after claim")
			}
		})
	}
}

func TestBoundaryMCPRebuildGeneratedConfig(t *testing.T) {
	for _, restricted := range []bool{false, true} {
		t.Run(map[bool]string{false: "claims", true: "list"}[restricted], func(t *testing.T) {
			work, member := mcpFixture(t)
			first := boundary{Path: work, EnginesMode: policyAny, ModelsMode: policyAny, MCP: []string{"kanban-work"}}
			second := boundary{Path: member, EnginesMode: policyAny, ModelsMode: policyAny, MCPMode: policyAny}
			if restricted {
				second.MCPMode = ""
				second.MCP = []string{"docs"}
			}
			declareBoundaries(t, first, second)
			argv, _, err := withMCPLimit(Spec{Dir: work}, []string{"claude"})
			if err != nil {
				t.Fatal(err)
			}
			_, previous := mcpFile(t, argv)
			for _, equal := range []bool{false, true} {
				reused := slices.Clone(argv)
				if equal {
					i := slices.Index(reused, "--mcp-config")
					reused = append(reused[:i], "--mcp-config="+previous)
				}
				out, _, err := withMCPLimit(Spec{Dir: member}, reused)
				if err != nil {
					t.Fatal(err)
				}
				names, path := mcpFile(t, out)
				if path == previous || slices.Contains(out, previous) || slices.Contains(names, "kanban-work") || slices.Contains(names, "board-copy") || !slices.Contains(names, "docs") {
					t.Fatal(out, names)
				}
			}
		})
	}
}

func TestBoundaryRepairCommandNewline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "folder\nsecond 'folder'")
	g := boundaryGroup{Name: "blocked", Folders: []boundaryFolder{{Path: dir}}}
	if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
		t.Fatal(err)
	}
	printed, errText := runBoundary("", "show", dir)
	if errText != "" {
		t.Fatal(errText)
	}
	command := boundaryFixCommand(g)
	if !strings.Contains(printed, command) {
		t.Fatal(printed, command)
	}
	// Let a real shell parse the printed command, then feed its arguments to the CLI.
	output, err := exec.Command("sh", "-c", `ptln() { printf '%s\000' "$@"; }; `+command).Output()
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(output), "\x00"), "\x00")
	if !reflect.DeepEqual(args, []string{"boundary", "edit", dir, "--engines", "any"}) {
		t.Fatalf("%q", args)
	}
	if out, err := runBoundary("", args[1:]...); err != "" {
		t.Fatal(out, err)
	}
	got := loadBoundaries().groups[0]
	if got.EnginesMode != policyAny || got.ModelsMode == policyAny {
		t.Fatal(got)
	}
}

func TestBoundaryRepairPreservesInterveningSave(t *testing.T) {
	for _, rule := range []string{"engines", "models"} {
		t.Run(rule, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			dir := realDir(t, t.TempDir(), "workspace")
			g := boundaryGroup{Name: "blocked", Folders: []boundaryFolder{{Path: dir}}}
			if rule == "models" {
				g.Engines = []string{"claude"}
			}
			if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
				t.Fatal(err)
			}
			acts := boundaryActions()
			repair := acts.repair
			acts.repair = func(snapshot boundaryGroup, r string) (string, error) {
				if err := boundaryEdit(dir, map[string]string{"--" + rule: map[string]string{"engines": "claude", "models": "specific"}[rule]}, io.Discard); err != nil {
					t.Fatal(err)
				}
				return repair(snapshot, r)
			}
			if _, err := boundaryRepairEmpty(acts, g); err == nil || !strings.Contains(err.Error(), "no longer empty") {
				t.Fatal(err)
			}
			got := loadBoundaries().groups[0]
			if got.EnginesMode == policyAny || got.ModelsMode == policyAny || !slices.Equal(got.Engines, []string{"claude"}) || rule == "models" && !slices.Equal(got.Models, []string{"specific"}) {
				t.Fatal(got)
			}
		})
	}
}

func TestBoundarySessionsPolicySummary(t *testing.T) {
	gs := []boundaryGroup{{Name: "defaults", EnginesMode: policyAny, ModelsMode: policyAny}, {Name: "blocked"}}
	m, _ := boundMenu(t, 120, 38, "%1", gs)
	m = m.regroup()
	got := menuSnapshot(m)
	if !strings.Contains(got, "any engine · any model") || !strings.Contains(got, "none · none") {
		t.Fatal(got)
	}
	checkGolden(t, "menu-bound-sessions-modes-120x38", m)
	m.bui.screen = bsPicker
	if got := menuSnapshot(m); !strings.Contains(got, "any engine · any model") || !strings.Contains(got, "none · none") {
		t.Fatal(got)
	}
}

func TestBoundaryMenuFormatWarningRealSave(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(map[bool]string{false: "detail", true: "folder-confirmation"}[confirm], func(t *testing.T) {
			m, _ := boundMenu(t, 120, 38, "%1", nil)
			dir := realDir(t, t.TempDir(), "workspace")
			if _, err := runBoundary("", "add", dir); err != "" {
				t.Fatal(err)
			}
			acts := boundaryActions()
			g := acts.groups()[0]
			m.bui.groups = []boundaryGroup{g}
			m.act.bound.groups, m.act.bound.edit = acts.groups, acts.edit
			m, _ = m.openForm(&g, bsDetail)
			m.bui.form.mcpMode = policyAny
			if confirm {
				m.bui.form.add = realDir(t, t.TempDir(), "second")
			}
			result, _ := m.saveForm()
			m = result.(menuModel)
			if confirm && m.bui.screen != bsConfirm || !confirm && m.bui.screen != bsDetail {
				t.Fatal(m.bui.screen, m.bui.note)
			}
			if !strings.Contains(menuSnapshot(m), "refuse every launch until upgraded") {
				t.Fatal(menuSnapshot(m))
			}
		})
	}
}

func TestBoundaryAnyRefusalPolicyText(t *testing.T) {
	g := boundaryGroup{Name: "defaults", EnginesMode: policyAny, ModelsMode: policyAny}
	note := refusedNote(g, "gemini", &boundaryRefusal{rule: "unavailable"})
	if !strings.Contains(note, "any engine on any model") || !strings.Contains(note, "n start claude") {
		t.Fatal(note)
	}
	b := g.rules(boundaryFolder{Path: "/"})
	sp := Spec{Dir: "/", Argv: []string{"claude", "--agents", `{"helper":{"model":"other"}}`}}
	if why := boundaryRule(&b, &sp, "/"); !strings.Contains(why, "any model") {
		t.Fatal(why)
	}
}

func TestBoundaryWebAnyRefusalModes(t *testing.T) {
	x := newBWFix(t)
	g := x.f.groups[0]
	g.EnginesMode, g.ModelsMode = policyAny, policyAny
	g.Engines, g.Models = nil, nil
	g.DefaultModel = ""
	x.f.groups[0] = g
	x.acts.launch = func(string, string, string) error { return &boundaryRefusal{rule: "refused"} }
	code, v := x.post("/api/boundaries/start", map[string]any{"b": g.key(), "folder": g.Folders[0].Path, "engine": "claude"})
	if code != 409 {
		t.Fatal(code, v)
	}
	r := v["refused"].(map[string]any)
	if r["engines_mode"] != "any" || r["models_mode"] != "any" || !slices.ContainsFunc(r["engines"].([]any), func(v any) bool { return v == "claude" }) {
		t.Fatal(r)
	}
}

func TestBoundaryMCPGeneratedConfigPartylineOnly(t *testing.T) {
	work, member := mcpFixture(t)
	declareBoundaries(t, boundary{Path: work, EnginesMode: policyAny, ModelsMode: policyAny, MCP: []string{"docs"}}, boundary{Path: member, EnginesMode: policyAny, ModelsMode: policyAny})
	argv, _, err := withMCPLimit(Spec{Dir: work}, []string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	_, old := mcpFile(t, argv)
	out, _, err := withMCPLimit(Spec{Dir: member}, argv)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(out, old) || slices.Contains(out, "--mcp-config") || !slices.Contains(out, "--strict-mcp-config") {
		t.Fatal(out)
	}
}
