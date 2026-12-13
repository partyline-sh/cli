package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func chooseRemoteAccess(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := remoteAccess([]string{"on", id}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
}

// Existing phone tests exercise an explicitly chosen session. Untagged terminal
// fixtures get a stable terminal key; production never assigns one on a read.
func chooseRemotePane(t *testing.T, pane string) {
	t.Helper()
	sp, ok := paneSpec(pane)
	id := remoteConversationID(sp.Engine, sp.Key)
	if !ok || id == "" {
		if len(sp.Argv) == 0 {
			sp.Argv = []string{"/bin/sh"}
		}
		id = "terminal:test-" + strings.TrimPrefix(pane, "%")
		sp.Key = id
		tagTmuxPane(pane, sp)
	}
	chooseRemoteAccess(t, id)
}

// standInEngine is a script named like an engine that only sleeps: launching it records the
// pane as that engine's conversation without starting an engine. Use an engine the launch does
// not wrap in Partyline's own binary (claude and codex are wrapped), which a test binary is not.
func standInEngine(t *testing.T, engine string) []string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), engine)
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return []string{bin}
}

// phoneRefusalLog is what the computer recorded about refusals: the detail a phone is not sent.
func phoneRefusalLog(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(relayDir(), "session.log"))
	return string(b)
}
