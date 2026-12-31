package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestBoundaryFolderOnlyNames(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	for _, rel := range []string{"a/api", "b/api", strings.Repeat("x", 50)} {
		dir := realDir(t, root, rel)
		if out, err := runBoundary("", "add", dir); err != "" {
			t.Fatal(out, err)
		}
	}
	gs := loadBoundaries().groups
	if gs[0].Name != "api" || gs[1].Name != "api-2" || len(gs[2].Name) != boundaryNameMax {
		t.Fatal(gs)
	}
}

func TestBoundaryAnyEngineRefusalReason(t *testing.T) {
	b := boundary{Path: "/", EnginesMode: policyAny, ModelsMode: policyAny}
	sp := Spec{Argv: []string{"gemini"}}
	why := boundaryRule(&b, &sp, "/")
	if !strings.Contains(why, "claude") || !strings.Contains(why, "codex") || !strings.Contains(why, boundaryEngineReason("gemini")) || strings.Contains(why, "no engine") {
		t.Fatal(why)
	}
}

func TestBoundaryMCPAnyUnsupportedEngine(t *testing.T) {
	work, _ := mcpFixture(t)
	b := boundary{Path: work, Engines: []string{"gemini"}, ModelsMode: policyAny, MCPMode: policyAny}
	declareBoundaries(t, b)
	sp := Spec{Dir: work, Argv: []string{"gemini"}}
	if _, _, err := withMCPLimit(sp, sp.Argv); err == nil || !strings.Contains(err.Error(), "reads no MCP configuration") {
		t.Fatal(err)
	}
}

func TestBoundaryMCPAnyNoClaimsNeedsNoScan(t *testing.T) {
	work, _ := mcpFixture(t)
	declareBoundaries(t, boundary{Path: work, EnginesMode: policyAny, ModelsMode: policyAny, MCPMode: policyAny})
	previous := mcpScanners["claude"]
	mcpScanners["claude"] = func(string, string) ([]mcpServer, error) { return nil, fmt.Errorf("must not scan") }
	t.Cleanup(func() { mcpScanners["claude"] = previous })
	sp := Spec{Dir: work, Argv: []string{"claude", "--mcp-config", "{}"}}
	out, _, err := withMCPLimit(sp, sp.Argv)
	if err != nil || !reflect.DeepEqual(out, sp.Argv) {
		t.Fatal(out, err)
	}
}

func TestBoundaryMCPAnyLaunchOnlyDefinitions(t *testing.T) {
	work, outside := mcpFixture(t)
	declareBoundaries(t,
		boundary{Path: work, EnginesMode: policyAny, ModelsMode: policyAny, MCP: []string{"claimed"}},
		boundary{Path: outside, EnginesMode: policyAny, ModelsMode: policyAny, MCPMode: policyAny})
	// No configured server matches the claimed name. Arguments must still be checked,
	// including an alias whose identity is not available to the configuration scanner.
	for _, argv := range [][]string{
		{"claude", "--mcp-config", `{"mcpServers":{"claimed":{"command":"private-server"}}}`},
		{"codex", "-c", `mcp_servers.claimed.command="private-server"`},
		{"codex", "-c", `mcp_servers.alias.command="private-server"`},
	} {
		sp := Spec{Dir: outside, Argv: argv}
		l, err := mcpLimitFor(sp, argv)
		if err != nil || len(l.withheld) != 0 || !slices.Contains(l.claims, "claimed") {
			t.Fatal(l, err)
		}
		if _, _, err := withMCPLimit(sp, argv); err == nil {
			t.Fatalf("unchecked definition: %v", argv)
		}
	}
}

func TestBoundaryWebRenamePreservesRules(t *testing.T) {
	x := newBWFix(t)
	g := x.f.groups[0]
	g.MCP, g.DefaultModel = []string{"claimed"}, "acme/secure-large"
	x.f.groups[0] = g
	called := false
	x.acts.edit = func(g boundaryGroup, flags map[string]string) (string, error) {
		called = true
		if !reflect.DeepEqual(flags, map[string]string{"--name": "renamed"}) {
			t.Fatalf("partial edit reset rules: %v", flags)
		}
		next, err := g.rules(boundaryFolder{}).apply(flags).applyMCP(flags)
		if err != nil || next.DefaultModel != g.DefaultModel || !reflect.DeepEqual(next.MCP, g.MCP) {
			t.Fatal(next, err)
		}
		return "", nil
	}
	code, v := x.post("/api/boundaries/edit", map[string]any{"b": g.key(), "rename": true, "name": "renamed"})
	if code != 200 || !called {
		t.Fatal(code, v, called)
	}
	var f bwRules
	if err := strictJSON([]byte(`{"default_model":""}`), &f); err != nil {
		t.Fatal(err)
	}
	flags, err := f.flags()
	if value, supplied := flags["--default-model"]; err != nil || !supplied || value != "" {
		t.Fatal(flags, err)
	}
}

func TestBoundaryMultiFolderMCPUpgradeWarning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	g := boundaryGroup{Name: "group", Engines: []string{"claude"}, Models: []string{"*"},
		Folders: []boundaryFolder{{Path: realDir(t, t.TempDir(), "a")}, {Path: realDir(t, t.TempDir(), "b")}}}
	if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
		t.Fatal(err)
	}
	out, err := runBoundary("", "edit", "--boundary", "group", "--mcp", "any")
	if err != "" || strings.Count(out, "refuse every launch until upgraded") != 1 {
		t.Fatal(out, err)
	}
	out, err = runBoundary("", "edit", "--boundary", "group", "--name", "renamed")
	if err != "" || strings.Contains(out, "refuse every launch") {
		t.Fatal(out, err)
	}
}

func TestBoundaryMenuFolderOnlyName(t *testing.T) {
	m, _ := boundMenu(t, 120, 38, "%1", nil)
	m, _ = m.openForm(nil, bsNone)
	m.bui.form.add = "/work/folder"
	called := false
	m.act.bound.create = func(name string, flags map[string]string) (string, error) {
		called = true
		if name != "folder" {
			t.Fatal(name)
		}
		return "", nil
	}
	m.saveForm()
	if !called {
		t.Fatal("did not create")
	}
}

// Both declarations are intentionally adjacent to dispatch; this test fails if
// an enforcement path is added or removed without updating availability.
func TestBoundaryMCPDispatchCoverage(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "boundary_mcp_argv.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "withMCPLimit" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			id, ok := sw.Tag.(*ast.Ident)
			if !ok || id.Name != "name" {
				return true
			}
			for _, stmt := range sw.Body.List {
				for _, expr := range stmt.(*ast.CaseClause).List {
					lit, ok := expr.(*ast.BasicLit)
					if ok {
						name, _ := strconv.Unquote(lit.Value)
						names[name] = true
					}
				}
			}
			return true
		})
	}
	for _, name := range []string{"claude", "codex", "opencode", "gemini", "unknown"} {
		if boundaryMCPEnforced(name) != names[name] {
			t.Fatalf("%s dispatch=%v", name, names)
		}
	}
	if len(names) != 3 {
		t.Fatal(names)
	}
}

// Engine/model defaults have a legacy projection; only MCP any needs an upgrade.
func TestBoundaryDefaultModesNeedNoUpgrade(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "workspace")
	out, err := runBoundary("", "add", dir)
	if err != "" || strings.Contains(out, "refuse every launch until upgraded") {
		t.Fatal(out, err)
	}
	var old struct {
		Boundaries []struct {
			ID           string
			Path         string
			Label        string
			Engines      []string
			Models       []string
			DefaultModel string `json:"default_model"`
			MCP          []string
		} `json:"boundaries"`
	}
	if err := strictJSON([]byte(mustRead(t, boundariesPath())), &old); err != nil {
		t.Fatal(err)
	}
}

func TestBoundaryWebFolderOnlyPlanAndSave(t *testing.T) {
	x := newBWFix(t)
	dir := realDir(t, x.home, "folder")
	form := map[string]any{"folders": []string{dir}}
	code, v := x.post("/api/boundaries/create/plan", form)
	if code != 200 || !strings.Contains(v["same"].(string), "ptln boundary new folder --engines any --models any") {
		t.Fatal(code, v)
	}
	p := v["plans"].([]any)[0].(map[string]any)
	form["plans"] = map[string]string{p["folder"].(string): p["id"].(string)}
	code, v = x.post("/api/boundaries/create", form)
	if code != 200 || v["created"] != true || !strings.HasPrefix(x.f.calls[0], "new folder ") {
		t.Fatal(code, v, x.f.calls)
	}
}
