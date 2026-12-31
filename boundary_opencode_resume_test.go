package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Inside a boundary, opencode's attach, serve and web are refused, and a resumed session is
// allowed only when opencode's store says its most recent model is allowed: in either table
// generation, by id (--session, -s, --session=) or by folder (--continue, -c).
func TestBoundaryOpencodeResumeReadsTheSessionsModel(t *testing.T) {
	opencodeVersion(t, 2)
	dir := secureBoundary(t, "opencode")
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(`{"model": "acme/secure-large"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := func(argv ...string) Spec { return Spec{Label: "opencode · work", Argv: argv, Dir: dir} }
	allowed := func(argv ...string) {
		t.Helper()
		s := sp(argv...)
		if err := boundaryAllowsLaunch(&s); err != nil {
			t.Errorf("%q: %v", argv, err)
		}
	}
	refused := func(want string, argv ...string) {
		t.Helper()
		if got := refusal(t, sp(argv...)); !strings.Contains(got, want) {
			t.Errorf("%q:\n got %s\nwant %s", argv, got, want)
		}
	}
	for _, sub := range []string{"attach", "serve", "web"} {
		refused("`opencode "+sub+"` serves a session or attaches to one served elsewhere", "opencode", sub)
		refused("`opencode "+sub+"` serves", "opencode", "--print-logs", sub, "http://localhost:4096")
	}
	allowed("opencode")

	// No store: nothing can be read about the session it resumes.
	refused("resumes the opencode session ses_a, whose model cannot be read from opencode's store", "opencode", "--session", "ses_a")
	refused("resumes the most recent opencode session in "+dir+", whose model cannot be read", "opencode", "--continue")
	refused("--session has no value", "opencode", "--session")

	store := opencodeStore(t, os.Getenv("HOME"))
	store(`INSERT INTO session VALUES ('ses_a', '/elsewhere')`, // opencode 1
		`INSERT INTO message VALUES ('a1', 'ses_a', 100, '{"role":"assistant","providerID":"acme","modelID":"secure-large"}')`,
		`INSERT INTO session_v2 VALUES ('ses_b', '/elsewhere')`, // opencode 2
		`INSERT INTO session_message VALUES ('b1', 'ses_b', 'assistant', 1, 100, '{"model":{"providerID":"acme","id":"secure-large"}}')`,
		`INSERT INTO session_message VALUES ('b2', 'ses_b', 'assistant', 2, 200, '{"model":{"providerID":"other","id":"large"}}')`,
		`INSERT INTO session_v2 VALUES ('ses_c', '`+dir+`')`,
		`INSERT INTO session_message VALUES ('c1', 'ses_c', 'assistant', 1, 300, '{"model":{"providerID":"other","id":"large"}}')`)
	for _, argv := range [][]string{{"opencode", "--session", "ses_a"}, {"opencode", "-s", "ses_a"}, {"opencode", "--session=ses_a"}, {"opencode", "-sses_a"}} {
		allowed(argv...)
	}
	refused("resumes the opencode session ses_b, which last ran on other/large, and the boundary "+dir+" allows only the model acme/secure-*", "opencode", "-s", "ses_b")
	for _, flag := range []string{"--continue", "-c"} {
		refused("resumes the most recent opencode session in "+dir+", which last ran on other/large", "opencode", flag)
	}
	store(`INSERT INTO session_message VALUES ('c2', 'ses_c', 'assistant', 2, 400, '{"model":{"providerID":"acme","id":"secure-small"}}')`)
	allowed("opencode", "--continue")
}
