package main

import (
	"os"
	"path/filepath"
	"testing"
)

// llms_roots_test.go already covers ADOPTION itself (idempotence, resume env, tagging, corrupt
// files). What was missing was a DOOR: the capability existed and the only way in was a modal that
// appears when you have ZERO sessions, so anyone with a session of their own could never reach it.
// These cover the door — the end-to-end path a person actually walks, and the doctor line that tells
// them the door is there.

// The exact reported case: a session started as `HOME=/home/abc claude --resume <id>` lives under
// /home/abc/.claude and is invisible to a manager running as someone else.
func TestASessionUnderAnotherHomeIsFoundOnceAdopted(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	other := t.TempDir()
	dir := filepath.Join(other, ".claude", "projects", "-tmp-proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"role":"user","content":"hi"},"cwd":"/tmp/proj"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "aaaaaaaa-1111-2222-3333-444444444444.jsonl"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	// Invisible first — otherwise the assertion below proves nothing.
	if n := len(collectSessions()); n != 0 {
		t.Fatalf("the foreign home was already visible (%d sessions); this test cannot show adoption did anything", n)
	}
	if err := addSessionRoot(other); err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, s := range collectSessions() {
		if s.root == other {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("after adopting, the session is still not listed (%d found) — the door leads nowhere", seen)
	}
}
