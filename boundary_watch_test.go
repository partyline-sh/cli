package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opencodeStore makes an opencode database in home with the tables of both generations, as far
// as the model lookup reads them, and returns a function that runs statements on it.
func opencodeStore(t *testing.T, home string) func(statements ...string) {
	t.Helper()
	path := opencodeDB(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(statements ...string) {
		t.Helper()
		for _, s := range statements {
			if _, err := db.Exec(s); err != nil {
				t.Fatal(s, err)
			}
		}
	}
	exec(`CREATE TABLE session (id text PRIMARY KEY, directory text NOT NULL)`,
		`CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL, data text NOT NULL)`,
		`CREATE TABLE session_v2 (id text PRIMARY KEY, directory text NOT NULL)`,
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, data text NOT NULL)`)
	return exec
}

// After launch, a session its engine records on a model outside its boundary's list is marked
// and reported once; one on an allowed model is not; and where the store says nothing, is
// unreadable or is locked, nothing is marked and the model is "not known". The stores are
// fixtures: a Claude and a Codex history file, and an opencode database of each generation.
func TestSessionOutsideItsBoundaryIsFlagged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-boundary-watch-unused")
	inside := resolveDir(t.TempDir())
	declareBoundaries(t, boundary{Path: inside, Label: "secure work", Engines: []string{"claude", "codex", "opencode"}, Models: []string{"acme/secure-*"}, DefaultModel: "acme/secure-large"})
	history := func(name, line string) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const claudeID, codexID = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	all := []aiSession{
		{Tool: "claude", ID: claudeID, storePath: history("claude.jsonl", `{"type":"assistant","message":{"model":"other/large"}}`)},
		{Tool: "codex", ID: codexID, storePath: history("codex.jsonl", `{"type":"turn_context","payload":{"model":"acme/secure-large"}}`)},
	}
	byID := map[string]aiSession{claudeID: all[0], codexID: all[1]}
	row := func(num, engine, key string) tmuxMenuItem {
		it := tmuxMenuItem{label: engine + " · work", num: num, paneID: "%" + num, sessKey: key, engine: engine, dir: filepath.Join(inside, "src")}
		if nativeSessionID(key) {
			it.nativeID = key
		}
		live := ""
		if accountEnv(engine) != "" {
			live = menuLiveModel(it, byID, all)
		}
		it.bound = boundaryMarkFor(it, live)
		return it
	}
	model := func(it tmuxMenuItem) string {
		if it.bound.outside {
			return "OUTSIDE " + it.bound.model
		}
		return it.bound.model
	}

	if got := model(row("1", "claude", claudeID)); got != "OUTSIDE other/large" {
		t.Errorf("a Claude session on a model outside the list: %q", got)
	}
	if got := model(row("2", "codex", codexID)); got != "acme/secure-large" {
		t.Errorf("a Codex session on an allowed model: %q", got)
	}
	// opencode: no store yet, then each generation, the newer message deciding.
	if got := model(row("3", "opencode", "new-opencode-1")); got != "" {
		t.Errorf("opencode with no store: %q", got)
	}
	store := opencodeStore(t, home)
	dir := filepath.Join(inside, "src")
	store(`INSERT INTO session VALUES ('ses_old', '`+dir+`')`,
		`INSERT INTO message VALUES ('m1', 'ses_old', 100, '{"role":"user"}')`,
		`INSERT INTO message VALUES ('m2', 'ses_old', 200, '{"role":"assistant","providerID":"acme","modelID":"secure-small"}')`)
	if got := model(row("3", "opencode", "new-opencode-1")); got != "acme/secure-small" {
		t.Errorf("opencode, the older tables, found by the session's folder: %q", got)
	}
	store(`INSERT INTO session_v2 VALUES ('ses_new', '`+dir+`')`, `INSERT INTO session_v2 VALUES ('ses_else', '/somewhere/else')`,
		`INSERT INTO session_message VALUES ('n1', 'ses_new', 'user', 1, 300, '{}')`,
		`INSERT INTO session_message VALUES ('n2', 'ses_new', 'assistant', 2, 400, '{"model":{"providerID":"other","id":"large"}}')`,
		`INSERT INTO session_message VALUES ('n3', 'ses_else', 'assistant', 1, 900, '{"model":{"providerID":"acme","id":"secure-large"}}')`)
	if got := model(row("3", "opencode", "new-opencode-1")); got != "OUTSIDE other/large" {
		t.Errorf("opencode, the newer tables, the newest message deciding: %q", got)
	}
	if got := model(row("3", "opencode", "ses_old")); got != "acme/secure-small" {
		t.Errorf("opencode, a session resumed by its own id: %q", got)
	}
	if got := model(row("4", "gemini", "new-gemini-1")); got != "" {
		t.Errorf("an engine whose store records no model: %q", got)
	}

	// Reported once: the same session on the same model says nothing a second time, even after
	// the first notice has been shown and cleared.
	outside := row("3", "opencode", "new-opencode-1")
	boundaryReportOutside(outside, outside.bound)
	notices := pendingNotices()
	if len(notices) != 1 {
		t.Fatalf("notices: %v", notices)
	}
	text, _ := os.ReadFile(notices[0])
	want := "tab 3 (opencode · work) is OUTSIDE ITS BOUNDARY: its engine records it on other/large, and the boundary " + inside + " allows only acme/secure-*. Partyline has not stopped it. Close it, put it back on an allowed model, or change the boundary. `ptln boundary check " + dir + "` shows the boundary and its sessions.\n"
	if string(text) != want {
		t.Errorf("notice:\n got %s\nwant %s", text, want)
	}
	_ = os.Remove(notices[0])
	boundaryReportOutside(outside, outside.bound)
	if again := pendingNotices(); len(again) != 0 {
		t.Errorf("the same session was reported twice: %v", again)
	}

	// `ptln boundary check` lists the sessions running in the boundary with the model each is on.
	prev := boundaryOpenSessions
	t.Cleanup(func() { boundaryOpenSessions = prev })
	boundaryOpenSessions = func() []tmuxMenuItem {
		return []tmuxMenuItem{row("1", "claude", claudeID), row("2", "codex", codexID), row("3", "opencode", "new-opencode-1"), row("4", "gemini", "new-gemini-1")}
	}
	mcpNoted(inside) // the note about boundaries declared before their MCP list is tested apart
	out, errText := runBoundary("", "check", dir)
	sessions := "Sessions running in it (the model is the one the engine's own store records; \"not known\" where it records none or cannot be read):\n" +
		"  tab 1  claude  claude · work  OUTSIDE ITS BOUNDARY: on other/large\n" +
		"  tab 2  codex  codex · work  on acme/secure-large\n" +
		"  tab 3  opencode  opencode · work  OUTSIDE ITS BOUNDARY: on other/large\n" +
		"  tab 4  gemini  gemini · work  model not known\n"
	described := inside + "  (secure work)\n  engines        claude, codex, opencode\n  models         acme/secure-*\n  default model  acme/secure-large\n  mcp servers    none besides Partyline's own (partyline)\n"
	wantOutput(t, "check with sessions", out, errText, dir+" is in the boundary "+inside+": it is inside "+inside+", which is that boundary's path.\n"+described+boundaryOffList+sessions+boundaryLimits+mcpCheckText()+readBlockText(), "")
	boundaryOpenSessions = func() []tmuxMenuItem { return nil }
	out, errText = runBoundary("", "check", dir)
	wantOutput(t, "check with no sessions", out, errText, dir+" is in the boundary "+inside+": it is inside "+inside+", which is that boundary's path.\n"+described+boundaryOffList+"Sessions running in it: none.\n"+boundaryLimits+mcpCheckText()+readBlockText(), "")
	if !strings.Contains(boundaryOffList, "turn session sharing off there yourself") {
		t.Error("check does not remind the person about the engine's own sharing")
	}

	// A locked store, and one that is not a database: nothing is marked, the model is not known.
	lock, err := sql.Open("sqlite", "file:"+opencodeDB(home))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	lock.SetMaxOpenConns(1)
	if _, err := lock.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	if it := row("3", "opencode", "new-opencode-1"); it.bound.outside || it.bound.model != "" || !it.bound.in {
		t.Errorf("a locked store: %+v", it.bound)
	}
	if _, err := lock.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(opencodeDB(other)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opencodeDB(other), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := opencodeSessionModel(other, "", dir); got != "" {
		t.Errorf("a store that cannot be read: %q", got)
	}
	unreadable := row("1", "claude", claudeID)
	byID[claudeID] = aiSession{Tool: "claude", ID: claudeID, storePath: filepath.Join(t.TempDir(), "gone.jsonl")}
	if unreadable = row("1", "claude", claudeID); unreadable.bound.outside || unreadable.bound.model != "" {
		t.Errorf("a history that cannot be read: %+v", unreadable.bound)
	}
}
