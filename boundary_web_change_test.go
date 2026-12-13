package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Boundaries page's changes to the boundaries themselves (boundary_web_test.go has the
// fixture): folders, removal, create, edit, and starting a session.

// A folder joins on its own (the folder must be in the home folder), and taking one out and
// removing the boundary are done only while what was shown still holds.
func TestBoundaryWebFoldersAndRemoval(t *testing.T) {
	x := newBWFix(t)
	dir := filepath.Join(x.home, "work", "ledger")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	code, v := x.post("/api/boundaries/folder/plan", map[string]any{"b": fixFolder, "folder": "~/work/ledger"})
	if code != 200 {
		t.Fatalf("folder plan: %d %v", code, v)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if code, v = x.post("/api/boundaries/folder/add", map[string]any{"b": fixFolder, "folder": "~/work/ledger", "plan": planIDOf(t, v)}); code != 200 || x.f.calls[0] != "declare "+real+" --to FINANCE" {
		t.Errorf("folder add: %d %v %v", code, v, x.f.calls)
	}
	x.f.calls = nil
	code, v = x.post("/api/boundaries/folder/remove/plan", map[string]any{"b": fixFolder, "folder": fixFolder})
	rm, _ := v["removal"].(map[string]any)
	if code != 200 || !strings.Contains(rm["text"].(string), "tab 1 (billing api)") || !strings.Contains(rm["text"].(string), "the last folder") {
		t.Fatalf("folder out plan: %d %v", code, v)
	}
	if code, _ = x.post("/api/boundaries/folder/remove/plan", map[string]any{"b": fixFolder, "folder": "/etc"}); code != 400 {
		t.Errorf("a folder not in it: %d", code)
	}
	if code, v = x.post("/api/boundaries/folder/remove", map[string]any{"b": fixFolder, "folder": fixFolder, "plan": rm["id"]}); code != 200 || x.f.calls[0] != "rm "+fixFolder {
		t.Errorf("folder out: %d %v %v", code, v, x.f.calls)
	}
	x.f.calls = nil
	_, v = x.post("/api/boundaries/remove/plan", map[string]any{"b": "FINANCE"})
	rm = v["removal"].(map[string]any)
	x.f.rows = fixRows(func(it *tmuxMenuItem) { it.sessKey += "-new" }) // tab 1 now runs another session
	code, v = x.post("/api/boundaries/remove", map[string]any{"b": "FINANCE", "plan": rm["id"]})
	if code != 409 || v["changed"] != true || v["removal"].(map[string]any)["id"] == rm["id"] || len(x.f.calls) != 0 {
		t.Errorf("stale removal: %d %v %v", code, v, x.f.calls)
	}
	rm = v["removal"].(map[string]any)
	if code, v = x.post("/api/boundaries/remove", map[string]any{"b": "FINANCE", "plan": rm["id"]}); code != 200 || v["note"] != "boundary removed: FINANCE" {
		t.Errorf("removal: %d %v %v", code, v, x.f.calls)
	}
}

// Creating a boundary: the plan for each folder, a stale id refused with the new plans, a refusal
// of the rules in the command's words, then new and each folder's add.
func TestBoundaryWebCreate(t *testing.T) {
	x := newBWFix(t)
	if err := os.MkdirAll(filepath.Join(x.home, "work", "ledger"), 0o755); err != nil {
		t.Fatal(err)
	}
	form := map[string]any{"name": "LEDGER", "engines": []string{"claude"}, "models": []string{"acme/secure-*"}, "default_model": "acme/secure-large",
		"mcp": []string{"partyline", "postgres-local"}, "folders": []string{"~/work/ledger/"}}
	code, v := x.post("/api/boundaries/create/plan", form)
	if code != 200 || len(v["plans"].([]any)) != 1 || !strings.Contains(v["same"].(string), "ptln boundary new LEDGER --engines claude") {
		t.Fatalf("create plan: %d %v", code, v)
	}
	p := v["plans"].([]any)[0].(map[string]any)
	form["plans"] = map[string]string{p["folder"].(string): "0000000000"}
	if code, v = x.post("/api/boundaries/create", form); code != 409 || v["changed"] != true || len(x.f.calls) != 0 {
		t.Errorf("stale create: %d %v %v", code, v, x.f.calls)
	}
	form["plans"] = map[string]string{p["folder"].(string): p["id"].(string)}
	code, v = x.post("/api/boundaries/create", form)
	if code != 200 || v["created"] != true || len(x.f.calls) < 2 || x.f.calls[0] != "new LEDGER engines=claude models=acme/secure-* mcp=postgres-local" ||
		x.f.calls[1] != "declare "+p["folder"].(string)+" --to LEDGER" {
		t.Errorf("create: %d %v %v", code, v, x.f.calls)
	}
	// The name is taken now: boundaryNewGroup's refusal, word for word, before anything is done.
	x.f.calls = nil
	if code, v = x.post("/api/boundaries/create/plan", form); code != 409 || v["error"] != `boundary not added: there is already a boundary named "LEDGER"` {
		t.Errorf("name taken: %d %v", code, v)
	}
	delete(form, "plans")
	form["name"] = ""
	if code, v = x.post("/api/boundaries/create/plan", form); code != 409 || v["error"] != "boundary not added: a boundary needs a name here (--name)" {
		t.Errorf("no name: %d %v", code, v)
	}
}

// Editing the rules: `edit`'s refusal passed through, and when the rules changed, what restarts
// to apply them.
func TestBoundaryWebEdit(t *testing.T) {
	x := newBWFix(t)
	x.f.failOn = "edit"
	form := map[string]any{"b": fixFolder, "name": "FINANCE", "engines": []string{"claude"}, "models": []string{"acme/secure-*"}, "default_model": "acme/secure-large"}
	if code, v := x.post("/api/boundaries/edit", form); code != 409 || v["error"] != "refused by the test" {
		t.Errorf("edit refused: %d %v", code, v)
	}
	x.f.failOn = ""
	edited := x.acts.edit
	x.acts.edit = func(g boundaryGroup, flags map[string]string) (string, error) {
		out, err := edited(g, flags)
		x.f.groups[0].Engines = splitList(flags["--engines"])
		return out, err
	}
	x.f.rows = fixRows(func(it *tmuxMenuItem) {
		if it.paneID == "%1" {
			it.rulesTag = fixGroups()[0].rulesHash()
		}
	})
	code, v := x.post("/api/boundaries/edit", form)
	if code != 200 || v["note"] != "Boundary FINANCE saved." || x.f.flags["--mcp"] != "none" || x.f.flags["--engines"] != "claude" {
		t.Fatalf("edit: %d %v %v", code, v, x.f.flags)
	}
	if r, ok := v["restart"].(map[string]any); !ok || r["kind"] != "restart" {
		t.Errorf("no restart plan after the rules changed: %v", v)
	}
}

// A new session: only in its folders, on what it allows; a refusal by the launch check comes back
// with its way out.
func TestBoundaryWebStart(t *testing.T) {
	x := newBWFix(t)
	ask := map[string]any{"b": fixFolder, "folder": fixFolder, "engine": "claude", "model": "acme/secure-large"}
	if code, v := x.post("/api/boundaries/start", ask); code != 200 || len(x.f.calls) != 1 || x.f.calls[0] != "launch "+fixFolder+" claude acme/secure-large" {
		t.Errorf("start: %d %v %v", code, v, x.f.calls)
	}
	x.f.calls = nil
	ask["model"] = "acme/standard"
	if code, v := x.post("/api/boundaries/start", ask); code != 409 || v["error"] != "not started: FINANCE does not offer acme/standard on claude" || len(x.f.calls) != 0 {
		t.Errorf("model not offered: %d %v", code, v)
	}
	ask["engine"], ask["model"] = "codex", ""
	if code, v := x.post("/api/boundaries/start", ask); code != 409 || v["error"] != "not started: codex is not allowed in FINANCE" {
		t.Errorf("engine not allowed: %d %v", code, v)
	}
	ask["engine"], ask["model"] = "opencode", "anything"
	x.f.failOn = "launch"
	code, v := x.post("/api/boundaries/start", ask)
	refused, _ := v["refused"].(map[string]any)
	if code != 409 || refused == nil || refused["instead"] != "opencode" || refused["rule"] != "opencode is not allowed to start on that model in FINANCE" ||
		x.f.calls[0] != "launch "+fixFolder+" opencode " || !strings.HasPrefix(v["error"].(string), "not started: not starting opencode: ") {
		t.Errorf("refused launch: %d %v %v", code, v, x.f.calls)
	}
}

// A new boundary's folders are planned before it exists: membership is asked of the boundaries as
// they will be once it is created and the folder has joined (boundaryJoinMember).
func TestBoundaryJoinMemberOfANewBoundary(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, _ = filepath.EvalSymlinks(dir)
	in := boundaryJoinMember(dir, boundaryGroup{Name: "LEDGER", Engines: []string{"claude"}, Models: []string{"acme/secure-*"}})
	for sub, want := range map[string]bool{dir: true, filepath.Join(dir, "sub"): true, t.TempDir(): false} {
		if got, err := in(sub); err != nil || got != want {
			t.Errorf("%s: in %v, %v; want %v", sub, got, err, want)
		}
	}
}
