package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBoundaryOldWriterIdenticalProjection(t *testing.T) {
	for _, atomic := range []bool{false, true} {
		t.Run(map[bool]string{false: "in-place", true: "replacement"}[atomic], func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			dir := realDir(t, t.TempDir(), "folder")
			if _, err := runBoundary("", "add", dir); err != "" {
				t.Fatal(err)
			}
			if b, err := boundaryForCached(dir); err != nil || b == nil || b.ModelsMode != policyAny {
				t.Fatal(b, err)
			}
			data := mustRead(t, boundariesPath())
			// An old writer can write exactly these bytes: there are no mode fields.
			var old oldBoundaryFile
			if err := strictJSON([]byte(data), &old); err != nil {
				t.Fatal(err)
			}
			if atomic {
				if err := relayPrivateFile(boundariesPath(), []byte(data)); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFixture(t, boundariesPath(), data)
			}
			// An old writer is another process, later: its write lands in a later timestamp tick.
			// Whole-second filesystems (HFS+) cannot tell two writes within one second apart, and
			// the bytes are identical, so move the time forward as a real later write would.
			later := time.Now().Add(2 * time.Second)
			if err := os.Chtimes(boundariesPath(), later, later); err != nil {
				t.Fatal(err)
			}
			b, err := boundaryForCached(dir)
			if err != nil || b == nil || b.ModelsMode == policyAny {
				t.Fatalf("%+v %v", b, err)
			}
			sp := Spec{Dir: dir, Argv: []string{"claude"}}
			if err := boundaryAllowsLaunch(&sp); err == nil {
				t.Fatal("old writer's explicit wildcard allowed unnamed model")
			}
		})
	}
}

func TestBoundaryCompanionRejectsWrongIndex(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	first := realDir(t, t.TempDir(), "first")
	second := realDir(t, t.TempDir(), "second")
	if _, err := runBoundary("", "add", first); err != "" {
		t.Fatal(err)
	}
	if _, err := runBoundary("", "add", second, "--engines", "claude,codex", "--models", "*"); err != "" {
		t.Fatal(err)
	}
	var meta boundaryLegacyModes
	if err := json.Unmarshal([]byte(mustRead(t, boundaryModesPath())), &meta); err != nil {
		t.Fatal(err)
	}
	meta.Modes[0].Index = 1
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, boundaryModesPath(), string(raw))
	gs := loadBoundaries().groups
	if gs[1].ModelsMode == policyAny || !reflect.DeepEqual(gs[1].Models, []string{"*"}) {
		t.Fatal(gs)
	}
}

func TestBoundaryCompanionSaveWindow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "folder")
	if _, err := runBoundary("", "add", dir); err != "" {
		t.Fatal(err)
	}
	gs := loadBoundaries().groups
	gs[0].Name = "renamed"
	data, err := json.MarshalIndent(struct {
		Boundaries []boundary `json:"boundaries"`
	}{legacyBoundaryRules(gs)}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	staged, err := os.CreateTemp(stateDir(), ".test-declaration-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(staged.Name())
	if _, err := staged.Write(data); err != nil {
		t.Fatal(err)
	}
	info, err := staged.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := staged.Close(); err != nil {
		t.Fatal(err)
	}
	if err := saveBoundaryModes(data, gs, info); err != nil {
		t.Fatal(err)
	}
	// The reader sees new metadata but still the old declaration.
	if g := loadBoundaries().groups[0]; g.ModelsMode != policyAny || g.Name == "renamed" {
		t.Fatal(g)
	}
	sp := Spec{Dir: dir, Argv: []string{"claude"}}
	if err := boundaryAllowsLaunch(&sp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staged.Name(), boundariesPath()); err != nil {
		t.Fatal(err)
	}
	if g := loadBoundaries().groups[0]; g.ModelsMode != policyAny || g.Name != "renamed" {
		t.Fatal(g)
	}
}

func TestBoundaryFolderNameSanitization(t *testing.T) {
	for _, base := range []string{"\x01 folder", "\x01 ", strings.Repeat("x", boundaryNameMax-1) + " " + "suffix"} {
		name := boundaryFolderName(nil, filepath.Join("/work", base))
		if err := checkGroupName(nil, -1, name); err != nil {
			t.Fatal(name, err)
		}
		duplicate := boundaryFolderName([]boundaryGroup{{Name: name}}, filepath.Join("/work", base))
		if duplicate == name || checkGroupName(nil, -1, duplicate) != nil {
			t.Fatal(duplicate)
		}
	}
}

func TestBoundaryMCPOutsideLaunchFlagsUnchanged(t *testing.T) {
	work, outside := mcpFixture(t)
	workBoundary(t, work, "claimed")
	for _, argv := range [][]string{
		{"claude", "--mcp-config", `{"mcpServers":{"extra":{"command":"extra-server"}}}`},
		{"codex", "-c", `mcp_servers.extra.command="extra-server"`},
	} {
		sp := Spec{Dir: outside, Argv: argv}
		out, tag, err := withMCPLimit(sp, argv)
		if err != nil || tag != "" || !reflect.DeepEqual(out, argv) {
			t.Fatal(out, tag, err)
		}
	}
}

func TestBoundaryMCPAnyDisableAndRestart(t *testing.T) {
	work, member := mcpFixture(t)
	any := boundary{Path: member, EnginesMode: policyAny, ModelsMode: policyAny, MCPMode: policyAny}
	claim := boundary{Path: work, EnginesMode: policyAny, ModelsMode: policyAny, MCP: []string{"claimed"}}
	declareBoundaries(t, any)
	sp := Spec{Dir: member, Argv: []string{"codex", "-c", `mcp_servers.alias.command="extra-server"`}}
	_, tag, err := withMCPLimit(sp, sp.Argv)
	if err != nil {
		t.Fatal(err)
	}
	running := runningSession{spec: sp, mcp: tag}
	if why := running.mcpCoverage(); why != "" {
		t.Fatal(why)
	}
	declareBoundaries(t, any, claim)
	if why := running.mcpCoverage(); why == "" {
		t.Fatal("launch-only definition missed restart")
	}
	disable := []string{"codex", "-c", "mcp_servers.unrelated.enabled=false"}
	out, _, err := withMCPLimit(Spec{Dir: member, Argv: disable}, disable)
	if err != nil || !reflect.DeepEqual(out, disable) {
		t.Fatal(out, err)
	}
	// Definitions and redirections still cannot bypass identity claims.
	if _, _, err := withMCPLimit(sp, sp.Argv); err == nil {
		t.Fatal("unchecked definition")
	}
}

func TestBoundaryMCPLiteralUppercaseNone(t *testing.T) {
	b, err := (boundary{}).applyMCP(map[string]string{"--mcp": "NONE"})
	if err != nil || !reflect.DeepEqual(b.MCP, []string{"NONE"}) {
		t.Fatal(b, err)
	}
}

func TestBoundaryWebUpgradeWarnings(t *testing.T) {
	for _, create := range []bool{false, true} {
		t.Run(map[bool]string{false: "edit", true: "create"}[create], func(t *testing.T) {
			x := newBWFix(t)
			real := boundaryActions()
			x.acts.groups, x.acts.edit, x.acts.create = real.groups, real.edit, real.create
			dir := realDir(t, x.home, "folder")
			if _, err := runBoundary("", "add", dir); err != "" {
				t.Fatal(err)
			}
			path := "/api/boundaries/edit"
			form := map[string]any{"b": dir, "mcp_mode": "any"}
			if create {
				path = "/api/boundaries/create"
				form = map[string]any{"name": "new-group", "mcp_mode": "any"}
			}
			code, v := x.post(path, form)
			if code != 200 || !strings.Contains(v["note"].(string), "refuse every launch until upgraded") {
				t.Fatal(code, v)
			}
			key := dir
			if create {
				key = "name:new-group"
			}
			code, v = x.post("/api/boundaries/edit", map[string]any{"b": key, "rename": true, "name": "renamed"})
			if code != 200 || strings.Contains(v["note"].(string), "refuse every launch") {
				t.Fatal(code, v)
			}
		})
	}
}

func TestBoundaryMenuModeSummaries(t *testing.T) {
	for _, any := range []bool{false, true} {
		g := boundaryGroup{Name: "folder", Folders: []boundaryFolder{{Path: "/work/folder"}}}
		if any {
			g.EnginesMode, g.ModelsMode = policyAny, policyAny
		}
		m, _ := boundMenu(t, 120, 38, "%1", []boundaryGroup{g})
		m = m.openHome()
		got := menuSnapshot(m)
		want := "none · none"
		if any {
			want = "any engine · any model"
		}
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
}
