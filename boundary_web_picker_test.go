package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBoundaryWebFolderOnlyDefaultsAndPlanGuard(t *testing.T) {
	x := newBWFix(t)
	code, list := x.get("/api/boundaries")
	wantDefaults := map[string]any{"engines_mode": "any", "models_mode": "any", "mcp_mode": "list"}
	if code != 200 || !reflect.DeepEqual(list["defaults"], wantDefaults) {
		t.Fatalf("form defaults: %d %v", code, list["defaults"])
	}
	if err := os.MkdirAll(filepath.Join(x.home, "work", "ledger"), 0755); err != nil {
		t.Fatal(err)
	}
	form := map[string]any{"folders": []string{"~/work/ledger"}}
	code, v := x.post("/api/boundaries/create/plan", form)
	if code != 200 {
		t.Fatalf("plan: %d %v", code, v)
	}
	p := v["plans"].([]any)[0].(map[string]any)
	for _, plans := range []map[string]string{nil, {p["folder"].(string): "stale"}} {
		form["plans"] = plans
		if code, v := x.post("/api/boundaries/create", form); code != 409 || len(x.f.calls) != 0 {
			t.Fatalf("guard: %d %v %v", code, v, x.f.calls)
		}
	}
	// Check the actual shared constructor, since this fixture's original create fake
	// records flags and otherwise predates policy modes.
	create := x.acts.create
	x.acts.create = func(name string, flags map[string]string) (string, error) {
		g, err := boundaryNewGroup(x.f.groups, name, flags)
		if err != nil {
			return "", err
		}
		if name != "ledger" || g.EnginesMode != policyAny || g.ModelsMode != policyAny || g.MCPMode == policyAny || len(g.MCP) != 0 {
			t.Errorf("defaults: %+v", g)
		}
		return create(name, flags)
	}
	form["plans"] = map[string]string{p["folder"].(string): p["id"].(string)}
	if code, v := x.post("/api/boundaries/create", form); code != 200 || v["created"] != true {
		t.Fatalf("create: %d %v", code, v)
	}
}

func TestBoundaryWebPickerSharedRules(t *testing.T) {
	x := newBWFix(t)
	x.acts.models = func(string) []string { return []string{"acme/secure", "acme/other"} }
	for _, mode := range []policyMode{policyAny, policyList} {
		code, v := x.post("/api/boundaries/picker", map[string]any{
			"rules":   map[string]any{"models_mode": mode, "models": []string{"*/secure", "provider/*-large", "ANY"}, "default_model": "provider/good-large"},
			"engines": []string{"claude"}, "candidate": "provider/", "prefix": true,
		})
		if code != 200 || v["valid"] != true || v["value"] != "provider/*" {
			t.Fatalf("picker: %d %v", code, v)
		}
		if v["covered"].(map[string]any)["acme/secure"] != "*/secure" {
			t.Fatal("preserved pattern coverage missing", v)
		}
		got := v["defaults"].([]any)
		want := []any{"provider/good-large", "ANY", "acme/secure"}
		if mode == policyAny {
			want = append(want, "acme/other")
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s defaults %v want %v", mode, got, want)
		}
	}
	for _, id := range []string{"", "bad space", "provider/*-large", "\n", strings.Repeat("x", 201)} {
		code, v := x.post("/api/boundaries/picker", map[string]any{"rules": map[string]any{}, "candidate": id})
		if code != 200 || v["valid"] != false {
			t.Errorf("invalid %q: %d %v", id, code, v)
		}
	}
}

func TestBoundaryWebLegacyAnyUnrelatedSave(t *testing.T) {
	x := newBWFix(t)
	for _, model := range []string{"any", "ANY"} {
		code, v := x.post("/api/boundaries/edit", map[string]any{"b": fixFolder, "models_mode": "list", "models": []string{model}})
		if code != 200 || x.f.flags["--models"] != "list:"+model {
			t.Errorf("literal %s: %d %v %v", model, code, v, x.f.flags)
		}
	}
}

func TestBoundaryWebEmptyRepairUsesSharedAction(t *testing.T) {
	x := newBWFix(t)
	x.f.groups[0].Models = nil
	code, v := x.get("/api/boundaries/one?b=FINANCE")
	if code != 200 || v["empty_rule"] != "models" {
		t.Fatalf("empty: %d %v", code, v)
	}
	called := false
	x.acts.repair = func(g boundaryGroup, rule string) (string, error) {
		called = true
		if rule != "models" || g.Name != "FINANCE" {
			t.Errorf("repair %s %+v", rule, g)
		}
		x.f.groups[0].ModelsMode = policyAny
		return "", nil
	}
	if code, v := x.post("/api/boundaries/repair", map[string]any{"b": "FINANCE", "rule": "models"}); code != 200 || !called {
		t.Fatalf("repair: %d %v", code, v)
	}
	if code, v := x.post("/api/boundaries/repair", map[string]any{"b": "FINANCE", "rule": "models"}); code != 409 {
		t.Fatalf("already repaired: %d %v", code, v)
	}
}

func TestBoundaryWebPickerSuggestedName(t *testing.T) {
	x := newBWFix(t)
	code, v := x.post("/api/boundaries/picker", map[string]any{"rules": map[string]any{"folders": []string{"~/work/FINANCE/"}}, "candidate": ""})
	if code != 200 || v["name"] != boundaryFolderName(x.f.groups, "~/work/FINANCE") {
		t.Fatalf("suggestion: %d %v", code, v)
	}
}

func TestBoundaryWebPickerLargeServerCatalog(t *testing.T) {
	x := newBWFix(t)
	catalog := make([]string, 1800)
	for i := range catalog {
		catalog[i] = fmt.Sprintf("provider/model-%04d", i)
	}
	raw, _ := json.Marshal(catalog)
	if len(raw) <= 16*1024 {
		t.Fatal("fixture must exceed request limit")
	}
	calls := 0
	x.acts.models = func(string) []string { calls++; return catalog }
	for _, engine := range []string{"claude", "codex"} {
		if code, _ := x.get("/api/boundaries/models?engine=" + engine); code != 200 {
			t.Fatal(code)
		}
	}
	code, v := x.post("/api/boundaries/picker", map[string]any{
		"engines":   []string{"claude", "codex"},
		"rules":     map[string]any{"models_mode": "list", "models": []string{"provider/*"}},
		"candidate": "provider/custom",
	})
	if code != 200 || v["valid"] != true || len(v["defaults"].([]any)) != len(catalog) || calls != 2 {
		t.Fatalf("code=%d valid=%v calls=%d", code, v["valid"], calls)
	}
	if v["covered"].(map[string]any)[catalog[0]] != "provider/*" {
		t.Fatal("missing shared matcher coverage")
	}
}

func TestBoundaryWebRepairStaleConfirmedRule(t *testing.T) {
	x := newBWFix(t)
	dir := realDir(t, t.TempDir(), "workspace")
	g := boundaryGroup{Name: "blocked", Folders: []boundaryFolder{{Path: dir}}}
	if err := withBoundaryLock(func() error { return saveBoundaryGroups([]boundaryGroup{g}) }); err != nil {
		t.Fatal(err)
	}
	x.acts.groups = func() []boundaryGroup { return loadBoundaries().groups }
	repair := boundaryActions().repair
	// A competing edit lands after the endpoint reads the group, before the locked repair.
	x.acts.repair = func(snapshot boundaryGroup, rule string) (string, error) {
		if err := boundaryEdit(dir, map[string]string{"--engines": "claude"}, io.Discard); err != nil {
			t.Fatal(err)
		}
		return repair(snapshot, rule)
	}
	code, _ := x.post("/api/boundaries/repair", map[string]any{"b": "blocked", "rule": "engines"})
	if code != 409 {
		t.Fatal(code)
	}
	want := loadBoundaries().groups[0]
	if want.EnginesMode == policyAny || want.ModelsMode == policyAny || len(want.Models) != 0 || !reflect.DeepEqual(want.Engines, []string{"claude"}) {
		t.Fatalf("changed rules: %+v", want)
	}
	// The stale confirmation also fails when the competing edit precedes the request.
	if code, _ := x.post("/api/boundaries/repair", map[string]any{"b": "blocked", "rule": "engines"}); code != 409 {
		t.Fatal(code)
	}
	if got := loadBoundaries().groups[0]; !reflect.DeepEqual(got, want) {
		t.Fatalf("stale request changed rules: %+v", got)
	}
}

func TestBoundaryWebPickerDeduplicatesEnginesBeforeListing(t *testing.T) {
	engines, err := bwPickerEngines([]string{"claude", "codex", "claude", "codex"})
	if err != nil || !reflect.DeepEqual(engines, []string{"claude", "codex"}) {
		t.Fatalf("catalog processing selection: %v %v", engines, err)
	}
	x := newBWFix(t)
	calls := 0
	x.acts.models = func(string) []string { calls++; return []string{"acme/one"} }
	ask := map[string]any{"rules": map[string]any{"models_mode": "any"}, "engines": []string{"claude", "claude", "claude"}}
	code, v := x.post("/api/boundaries/picker", ask)
	if code != 200 || calls != 1 || len(v["defaults"].([]any)) != 2 {
		t.Fatalf("%d %v calls=%d", code, v, calls)
	}
	bwForgetModels()
	ask["engines"] = make([]string, 33)
	if code, _ := x.post("/api/boundaries/picker", ask); code != 400 || calls != 1 {
		t.Fatalf("oversized: %d calls=%d", code, calls)
	}
	ask["engines"] = []string{"claude", "unknown"}
	if code, _ := x.post("/api/boundaries/picker", ask); code != 400 || calls != 1 {
		t.Fatalf("invalid: %d calls=%d", code, calls)
	}
}

func TestBoundaryWebModelsRetryRefreshesEmptyCache(t *testing.T) {
	x := newBWFix(t)
	calls := 0
	x.acts.models = func(string) []string {
		calls++
		if calls == 1 {
			return nil
		} // ListModels' command failure/timeout result.
		return []string{"acme/recovered"}
	}
	for i := 0; i < 2; i++ {
		code, v := x.get("/api/boundaries/models?engine=claude")
		if code != 200 || len(v["listed"].([]any)) != 0 || calls != 1 {
			t.Fatalf("empty cache: %d %v calls=%d", code, v, calls)
		}
	}
	for i := 0; i < 2; i++ {
		code, v := x.get("/api/boundaries/models?engine=claude&retry=1")
		if code != 200 || !reflect.DeepEqual(v["listed"], []any{"acme/recovered"}) || calls != 2 {
			t.Fatalf("retry: %d %v calls=%d", code, v, calls)
		}
	}
	code, v := x.post("/api/boundaries/picker", map[string]any{"rules": map[string]any{"models_mode": "any"}, "engines": []string{"claude"}})
	if code != 200 || !reflect.DeepEqual(v["defaults"], []any{"", "acme/recovered"}) {
		t.Fatalf("picker cache after retry: %d %v", code, v)
	}
}

func TestLocalPageExcludesTestManifest(t *testing.T) {
	for _, file := range []string{"localpage/package.json", "localpage/_tests.cjs", "localpage/_boundaryform.test.js", "localpage/card/_bridge.test.mjs"} {
		if _, err := localPageFiles.ReadFile(file); !os.IsNotExist(err) {
			t.Errorf("test asset embedded: %s: %v", file, err)
		}
	}
}

// New production asset types must be included in the embed directive as well.
func TestLocalPageEmbedsEveryProductionAsset(t *testing.T) {
	err := filepath.WalkDir("localpage", func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(entry.Name(), "_") || strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || entry.Name() == "package.json" || strings.Contains(entry.Name(), ".test.") {
			return nil
		}
		if _, err := localPageFiles.ReadFile(filepath.ToSlash(path)); err != nil {
			t.Errorf("production asset missing from embed: %s: %v", path, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
