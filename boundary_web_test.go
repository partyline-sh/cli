package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The Boundaries page's API on the menu's fixture (tmux_menu_bound_fixture_test.go): FINANCE
// holds /work/billing with tab 1 in it; tabs 2 to 5 are in no boundary. The actions are the
// menu's fake (fakeBound), so what each route asked the shared functions to do is recorded.

type bwFix struct {
	t      *testing.T
	w      *webFixture
	f      *fakeBound
	acts   *boundaryActs
	cookie string
	token  string
	home   string
}

func newBWFix(t *testing.T) *bwFix {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	f := &fakeBound{groups: fixGroups()}
	acts := f.acts()
	acts.launch = func(dir, engine, model string) error {
		f.calls = append(f.calls, "launch "+dir+" "+engine+" "+model)
		if f.failOn == "launch" {
			return &boundaryRefusal{what: engine, rule: engine + " is not allowed to start on that model in FINANCE"}
		}
		return nil
	}
	acts.create = func(name string, flags map[string]string) (string, error) {
		f.calls = append(f.calls, "new "+name+" engines="+flags["--engines"]+" models="+flags["--models"]+" mcp="+flags["--mcp"])
		if f.failOn == "new" {
			return "", &boundaryRefusal{rule: "x"}
		}
		f.groups = append(f.groups, boundaryGroup{Name: name, Engines: splitList(flags["--engines"]), Models: splitList(flags["--models"])})
		return "", nil
	}
	prev := boundaryWebActs
	bwForgetModels()
	t.Cleanup(func() { boundaryWebActs = prev; bwForgetModels() })
	boundaryWebActs = func() *boundaryActs { return acts }
	w := newWebFixture(t)
	return &bwFix{t: t, w: w, f: f, acts: acts, cookie: w.open(), token: w.page.headerToken(), home: home}
}

// get reads a route with the cookie.
func (x *bwFix) get(path string) (int, map[string]any) {
	x.t.Helper()
	res, body := x.w.do(webAsk{path: path, cookie: x.cookie})
	return res.StatusCode, decodeBW(x.t, body)
}

// post sends a change with the cookie and the token.
func (x *bwFix) post(path string, v any) (int, map[string]any) {
	x.t.Helper()
	raw, _ := json.Marshal(v)
	res, body := x.w.do(webAsk{method: http.MethodPost, path: path, cookie: x.cookie, token: x.token, body: string(raw)})
	return res.StatusCode, decodeBW(x.t, body)
}

func decodeBW(t *testing.T, body string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return map[string]any{"raw": body}
	}
	return v
}

func planIDOf(t *testing.T, v map[string]any) string {
	t.Helper()
	p, ok := v["plan"].(map[string]any)
	if !ok {
		t.Fatalf("no plan in %v", v)
	}
	return p["id"].(string)
}

var bwReads = []string{"/boundaries", "/api/boundaries", "/api/boundaries/one?b=FINANCE", "/api/boundaries/models?engine=claude", "/api/boundaries/folders?q=", "/api/boundaries/mcp"}

var bwChanges = []string{"/api/boundaries/picker", "/api/boundaries/repair", "/api/boundaries/create/plan", "/api/boundaries/create", "/api/boundaries/edit", "/api/boundaries/remove/plan", "/api/boundaries/remove",
	"/api/boundaries/folder/plan", "/api/boundaries/folder/add", "/api/boundaries/folder/remove/plan", "/api/boundaries/folder/remove",
	"/api/boundaries/move/plan", "/api/boundaries/move", "/api/boundaries/restart/plan", "/api/boundaries/restart",
	"/api/boundaries/restart-one/plan", "/api/boundaries/restart-one", "/api/boundaries/close/plan", "/api/boundaries/close", "/api/boundaries/start"}

// Every route keeps the page's rules: no cookie, another Host, a change without the token or from
// another origin, and the wrong method are refused before the route runs, and nothing is done.
func TestBoundaryWebAccess(t *testing.T) {
	x := newBWFix(t)
	body := `{"b":"FINANCE","session":"%1"}`
	for _, p := range bwReads {
		for what, a := range map[string]webAsk{
			"no cookie":    {path: p},
			"foreign Host": {path: p, cookie: x.cookie, host: "attacker.example:" + x.w.page.port},
		} {
			if res, got := x.w.do(a); res.StatusCode != http.StatusForbidden {
				t.Errorf("GET %s, %s: %d %q", p, what, res.StatusCode, got)
			}
		}
		if res, _ := x.w.do(webAsk{method: http.MethodPost, path: p, cookie: x.cookie, token: x.token}); res.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %d", p, res.StatusCode)
		}
		if res, got := x.w.do(webAsk{path: p, cookie: x.cookie}); res.StatusCode != http.StatusOK {
			t.Errorf("GET %s with the cookie: %d %q", p, res.StatusCode, got)
		}
	}
	for _, p := range bwChanges {
		for what, a := range map[string]webAsk{
			"no cookie":      {method: http.MethodPost, path: p, token: x.token, body: body},
			"no token":       {method: http.MethodPost, path: p, cookie: x.cookie, body: body},
			"wrong token":    {method: http.MethodPost, path: p, cookie: x.cookie, token: strings.Repeat("0", 64), body: body},
			"foreign origin": {method: http.MethodPost, path: p, cookie: x.cookie, token: x.token, origin: "http://attacker.example", body: body},
			"foreign Host":   {method: http.MethodPost, path: p, cookie: x.cookie, token: x.token, host: "attacker.example:" + x.w.page.port, body: body},
		} {
			if res, got := x.w.do(a); res.StatusCode != http.StatusForbidden {
				t.Errorf("POST %s, %s: %d %q", p, what, res.StatusCode, got)
			}
		}
		if res, _ := x.w.do(webAsk{path: p, cookie: x.cookie, token: x.token}); res.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("GET %s: %d", p, res.StatusCode)
		}
	}
	if len(x.f.calls) != 0 {
		t.Errorf("a refused request did something: %v", x.f.calls)
	}
}

// The list and one boundary: the summary's fields, the MCP list, what is off inside, and the
// sessions that could move in with whether the rules allow them.
func TestBoundaryWebReads(t *testing.T) {
	x := newBWFix(t)
	x.f.groups[0].MCP = []string{"postgres-local"}
	code, v := x.get("/api/boundaries")
	if code != 200 {
		t.Fatalf("list: %d %v", code, v)
	}
	b := v["boundaries"].([]any)[0].(map[string]any)
	if b["name"] != "FINANCE" || b["key"] != fixFolder || len(b["sessions"].([]any)) != 1 || b["mcp"].([]any)[0] != "postgres-local" {
		t.Errorf("boundary: %v", b)
	}
	if n := len(v["outside"].([]any)); n != 4 {
		t.Errorf("outside: %d", n)
	}
	if off := v["off"].([]any); len(off) < 5 || off[0].(map[string]any)["name"] != "Memory" {
		t.Errorf("off: %v", off)
	}
	code, v = x.get("/api/boundaries/one?b=" + fixFolder)
	if code != 200 {
		t.Fatalf("one: %d %v", code, v)
	}
	why := map[string]string{}
	for _, c := range v["candidates"].([]any) {
		c := c.(map[string]any)
		reason, _ := c["why"].(string)
		why[c["session"].(map[string]any)["tab"].(string)] = reason
		if c["allowed"] == true && reason != "" {
			t.Errorf("allowed with a reason: %v", c)
		}
	}
	if why["2"] != "" || why["3"] != "codex is not allowed in FINANCE" || why["4"] != "acme/standard is not on FINANCE's model list" {
		t.Errorf("candidates: %v", why)
	}
	if code, v = x.get("/api/boundaries/one?b=NOPE"); code != 404 || !strings.Contains(v["error"].(string), `no boundary is named "NOPE"`) {
		t.Errorf("unknown boundary: %d %v", code, v)
	}
	if code, v = x.get("/api/boundaries/models?engine=opencode&b=FINANCE"); code != 200 || v["offers"].([]any)[0] != startOpencodeModel {
		t.Errorf("opencode offers: %d %v", code, v)
	}
	if code, v = x.get("/api/boundaries/models?engine=codex&b=FINANCE"); code != 409 || v["error"] != "codex is not allowed in FINANCE" {
		t.Errorf("codex offers: %d %v", code, v)
	}
	if code, _ = x.get("/api/boundaries/models?engine=../../bin/sh"); code != 400 {
		t.Errorf("unknown engine: %d", code)
	}
}

// Every change refuses what it cannot read before it asks any shared function anything.
func TestBoundaryWebValidates(t *testing.T) {
	x := newBWFix(t)
	outside := t.TempDir() // not in HOME
	for what, c := range map[string]struct {
		path string
		body any
	}{
		"a pane that is not one":   {"/api/boundaries/move/plan", map[string]any{"b": "FINANCE", "session": "1; rm -rf ~"}},
		"a title for a session":    {"/api/boundaries/close/plan", map[string]any{"b": "FINANCE", "session": "billing api"}},
		"an unknown field":         {"/api/boundaries/restart/plan", map[string]any{"b": "FINANCE", "force": true}},
		"not JSON":                 {"/api/boundaries/restart/plan", "restart everything"},
		"no plan id":               {"/api/boundaries/restart", map[string]any{"b": "FINANCE"}},
		"a folder outside home":    {"/api/boundaries/folder/plan", map[string]any{"b": "FINANCE", "folder": outside}},
		"a folder through ..":      {"/api/boundaries/folder/plan", map[string]any{"b": "FINANCE", "folder": "~/../../etc"}},
		"a relative folder":        {"/api/boundaries/folder/plan", map[string]any{"b": "FINANCE", "folder": "work"}},
		"an unknown engine":        {"/api/boundaries/create/plan", map[string]any{"name": "LEDGER", "engines": []string{"bash"}}},
		"a model with a comma":     {"/api/boundaries/create/plan", map[string]any{"name": "LEDGER", "models": []string{"a,b"}}},
		"an MCP name with a space": {"/api/boundaries/create/plan", map[string]any{"name": "LEDGER", "mcp": []string{"a b"}}},
		"folders with the rules":   {"/api/boundaries/edit", map[string]any{"b": "FINANCE", "name": "FINANCE", "folders": []string{"~"}}},
		"a start in another folder": {"/api/boundaries/start", map[string]any{"b": "FINANCE", "folder": "/etc", "engine": "claude",
			"model": "acme/secure-large"}},
		"a start on an unknown engine": {"/api/boundaries/start", map[string]any{"b": "FINANCE", "folder": fixFolder, "engine": "sh"}},
	} {
		code, v := x.post(c.path, c.body)
		if code != http.StatusBadRequest || v["error"] == nil {
			t.Errorf("%s: %d %v", what, code, v)
		}
	}
	if len(x.f.calls) != 0 {
		t.Errorf("a refused change did something: %v", x.f.calls)
	}
}

// Moving a session in: the plan, a stale id answered with the new plan and nothing done, the
// right id done through moveNow, and a refusal by the rules passed through word for word.
func TestBoundaryWebMove(t *testing.T) {
	x := newBWFix(t)
	code, v := x.post("/api/boundaries/move/plan", map[string]any{"b": fixFolder, "session": "%2"})
	if code != 200 || v["head"] != "Move notes into FINANCE?" {
		t.Fatalf("plan: %d %v", code, v)
	}
	id := planIDOf(t, v)
	code, v = x.post("/api/boundaries/move", map[string]any{"b": fixFolder, "session": "%2", "plan": "0000000000"})
	if code != 409 || v["changed"] != true || v["error"] != planChangedNote || planIDOf(t, v) != id {
		t.Errorf("stale id: %d %v", code, v)
	}
	if len(x.f.calls) != 0 {
		t.Fatalf("a stale plan did something: %v", x.f.calls)
	}
	code, v = x.post("/api/boundaries/move", map[string]any{"b": fixFolder, "session": "%2", "plan": id, "later": true})
	if code != 200 || v["done"] != true || len(x.f.calls) == 0 || x.f.calls[0] != "declare "+fixOther+" --to FINANCE" {
		t.Errorf("move: %d %v %v", code, v, x.f.calls)
	}
	// The sessions changed between the plan and the move: the fresh plan comes back, nothing is done.
	x.f.calls = nil
	_, v = x.post("/api/boundaries/move/plan", map[string]any{"b": fixFolder, "session": "%2"})
	id = planIDOf(t, v)
	x.f.rows = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%2" {
			it.status = "active"
		}
	})
	code, v = x.post("/api/boundaries/move", map[string]any{"b": fixFolder, "session": "%2", "plan": id})
	if code != 409 || v["changed"] != true || planIDOf(t, v) == id || len(x.f.calls) != 0 {
		t.Errorf("changed sessions: %d %v %v", code, v, x.f.calls)
	}
	x.f.rows = nil
	// codex is not allowed: the shared plan's refusal, word for word.
	_, v = x.post("/api/boundaries/move/plan", map[string]any{"b": fixFolder, "session": "%3"})
	p := v["plan"].(map[string]any)
	if p["refused"] != "codex is not allowed in FINANCE" || !strings.Contains(p["advice"].(string), "never switched") {
		t.Fatalf("refused plan: %v", p)
	}
	code, v = x.post("/api/boundaries/move", map[string]any{"b": fixFolder, "session": "%3", "plan": p["id"]})
	if code != 409 || v["error"] != "not possible: codex is not allowed in FINANCE" || len(x.f.calls) != 0 {
		t.Errorf("refused move: %d %v %v", code, v, x.f.calls)
	}
	if code, v = x.post("/api/boundaries/move/plan", map[string]any{"b": fixFolder, "session": "%99"}); code != 409 || !strings.Contains(v["error"].(string), `no open session is "%99"`) {
		t.Errorf("no such session: %d %v", code, v)
	}
}

// Restart to apply, restart one, and close, each done only with the plan shown.
func TestBoundaryWebRestartAndClose(t *testing.T) {
	x := newBWFix(t)
	_, v := x.post("/api/boundaries/restart/plan", map[string]any{"b": fixFolder})
	code, v := x.post("/api/boundaries/restart", map[string]any{"b": fixFolder, "plan": planIDOf(t, v)})
	if code != 200 || !strings.Contains(strings.Join(x.f.calls, ";"), "restart 1 on acme/secure-large") {
		t.Errorf("restart: %d %v %v", code, v, x.f.calls)
	}
	x.f.calls = nil
	_, v = x.post("/api/boundaries/restart-one/plan", map[string]any{"b": fixFolder, "session": "%1"})
	code, v = x.post("/api/boundaries/restart-one", map[string]any{"b": fixFolder, "session": "%1", "plan": planIDOf(t, v)})
	if code != 200 || len(x.f.calls) != 1 || x.f.calls[0] != "restart 1 on acme/secure-large" {
		t.Errorf("restart one: %d %v %v", code, v, x.f.calls)
	}
	// A session in no boundary is not this boundary's to restart or close.
	if code, v = x.post("/api/boundaries/restart-one/plan", map[string]any{"b": fixFolder, "session": "%2"}); code != 409 || v["error"] != "tab 2 is not in FINANCE" {
		t.Errorf("restart one elsewhere: %d %v", code, v)
	}
	if code, v = x.post("/api/boundaries/close/plan", map[string]any{"b": fixFolder, "session": "%2"}); code != 409 || v["error"] != "tab 2 is not in FINANCE" {
		t.Errorf("close elsewhere: %d %v", code, v)
	}
	x.f.calls = nil
	code, v = x.post("/api/boundaries/close/plan", map[string]any{"b": fixFolder, "session": "%1"})
	if code != 200 || v["folder"] != fixFolder || !strings.HasPrefix(v["why"].(string), "It is in FINANCE because its folder is") {
		t.Fatalf("close plan: %d %v", code, v)
	}
	id := planIDOf(t, v)
	if code, _ = x.post("/api/boundaries/close", map[string]any{"b": fixFolder, "session": "%1", "plan": "ffffffffff"}); code != 409 || len(x.f.calls) != 0 {
		t.Errorf("stale close: %d %v", code, x.f.calls)
	}
	if code, v = x.post("/api/boundaries/close", map[string]any{"b": fixFolder, "session": "%1", "plan": id}); code != 200 || len(x.f.calls) != 1 || x.f.calls[0] != "close 1" {
		t.Errorf("close: %d %v %v", code, v, x.f.calls)
	}
	// A shared function that fails says so in its own words.
	x.f.calls, x.f.failOn = nil, "close"
	if code, v = x.post("/api/boundaries/close", map[string]any{"b": fixFolder, "session": "%1", "plan": id}); code != 200 || v["done"] != false || !strings.Contains(v["note"].(string), "refused by the test") {
		t.Errorf("close refused: %d %v", code, v)
	}
}
