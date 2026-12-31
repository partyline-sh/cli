package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// What the review of the Boundaries page asked for: plan ids that name their boundary and its
// rules, folder plans refused where the change would be, the name kept unless it is changed, and
// the engines' model lists asked once in a while, not on every request.

func TestPlanIDNamesItsBoundaryAndRules(t *testing.T) {
	g := fixGroups()[0]
	rows := fixItems()
	p := boundaryRestartPlan(g, rows)
	id := p.view(g, nil).ID
	if again := boundaryRestartPlan(g, rows).view(g, nil).ID; again != id {
		t.Fatalf("the same plan has two ids: %s %s", id, again)
	}
	other := g
	other.Name, other.Folders = "OTHER", []boundaryFolder{{Path: "/work/other"}}
	if p.view(other, nil).ID == id {
		t.Error("the same steps for another boundary have the same id")
	}
	edited := g
	edited.Models = []string{"acme/secure-large"}
	if p.view(edited, nil).ID == id {
		t.Error("the same steps under other rules have the same id")
	}
	// On the page: a plan shown before the rules changed is not done after.
	x := newBWFix(t)
	_, v := x.post("/api/boundaries/restart/plan", map[string]any{"b": fixFolder})
	shown := planIDOf(t, v)
	x.f.groups[0].MCP = []string{"postgres-local"}
	code, v := x.post("/api/boundaries/restart", map[string]any{"b": fixFolder, "plan": shown})
	if code != http.StatusConflict || v["changed"] != true || len(x.f.calls) != 0 {
		t.Errorf("a plan from before a rules edit: %d %v %v", code, v, x.f.calls)
	}
}

// A folder in, inside or equal to another boundary's folder is refused when its plan is shown, in
// the words `boundary add` refuses it with; a create with one creates nothing.
func TestBoundaryWebFolderInsideAnotherIsRefusedAtThePlan(t *testing.T) {
	x := newBWFix(t)
	pay := filepath.Join(x.home, "work", "pay")
	for _, d := range []string{"inner", "x"} {
		if err := os.MkdirAll(filepath.Join(pay, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pay, _ = filepath.EvalSymlinks(pay)
	x.f.groups = append(x.f.groups, boundaryGroup{Name: "PAYMENTS", Engines: []string{"claude"}, Models: []string{"acme/*"}, Folders: []boundaryFolder{{Path: pay}}})
	for _, folder := range []string{"~/work/pay", "~/work/pay/inner"} {
		code, v := x.post("/api/boundaries/folder/plan", map[string]any{"b": fixFolder, "folder": folder})
		p, _ := v["plan"].(map[string]any)
		if code != 200 || p == nil || !strings.Contains(p["refused"].(string), "is already in the boundary "+pay) || len(p["steps"].([]any)) != 0 {
			t.Errorf("%s: %d %v", folder, code, v)
		}
	}
	form := map[string]any{"name": "LEDGER", "engines": []string{"claude"}, "models": []string{"acme/*"}, "folders": []string{"~/work/pay/inner"}, "plans": map[string]string{}}
	if code, v := x.post("/api/boundaries/create", form); code != http.StatusConflict || !strings.Contains(v["error"].(string), "is already in the boundary") || len(x.f.calls) != 0 {
		t.Errorf("create inside another boundary: %d %v %v", code, v, x.f.calls)
	}
	// Two folders of one new boundary, the second inside the first: refused as add would refuse it.
	form["folders"] = []string{"~/work", "~/work/notes"}
	if err := os.MkdirAll(filepath.Join(x.home, "work", "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, v := x.post("/api/boundaries/create/plan", form); code != http.StatusConflict || !strings.Contains(v["error"].(string), "is already in") || len(x.f.calls) != 0 {
		t.Errorf("a folder inside another of the same create: %d %v", code, v)
	}
}

// Saving the rules leaves the name alone unless the page says it was changed.
func TestBoundaryWebEditKeepsTheName(t *testing.T) {
	x := newBWFix(t)
	form := map[string]any{"b": fixFolder, "name": "", "engines": []string{"claude", "opencode"}, "models": []string{"acme/secure-*"}, "default_model": "acme/secure-large"}
	if code, v := x.post("/api/boundaries/edit", form); code != 200 {
		t.Fatalf("edit: %d %v", code, v)
	}
	if _, named := x.f.flags["--name"]; named {
		t.Errorf("a name not changed was sent: %v", x.f.flags)
	}
	if _, v := x.get("/api/boundaries/one?b=" + fixFolder); v["named"] != true {
		t.Errorf("named: %v", v["named"])
	}
	form["rename"] = true
	if code, v := x.post("/api/boundaries/edit", form); code != 200 || x.f.flags["--name"] != "" {
		t.Errorf("a name cleared deliberately: %d %v %v", code, v, x.f.flags)
	}
}

// The engine's model list is asked once for a while, and requests at the same moment share one ask.
func TestBoundaryWebModelsAreAskedOnce(t *testing.T) {
	x := newBWFix(t)
	var mu sync.Mutex
	asked := 0
	release := make(chan struct{})
	x.acts.models = func(engine string) []string {
		mu.Lock()
		asked++
		mu.Unlock()
		<-release
		return []string{"acme/secure-large"}
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _ := x.w.do(webAsk{path: "/api/boundaries/models?engine=claude", cookie: x.cookie})
			if res.StatusCode != 200 {
				t.Errorf("models: %d", res.StatusCode)
			}
		}()
	}
	for {
		mu.Lock()
		n := asked
		mu.Unlock()
		if n > 0 {
			break
		}
	}
	close(release)
	wg.Wait()
	x.get("/api/boundaries/models?engine=claude&b=FINANCE")
	if asked != 1 {
		t.Errorf("the engine was asked %d times", asked)
	}
}
