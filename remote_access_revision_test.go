package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneSnapshotRejectsEmptyInclusion(t *testing.T) {
	tmuxTestServer(t, "ptln-review-empty-inclusion")
	openTagged(t, Spec{Engine: "codex", Key: "new-unclaimed", Label: "unclaimed-private-title", Argv: []string{"sleep", "60"}})
	if err := updateRemoteInclusions(func([]string) []string { return []string{""} }); err != nil {
		t.Fatal(err)
	}
	data, err := remoteSnapshot("sessions", "focus")
	if err != nil || len(data.([]map[string]string)) != 0 {
		t.Fatal(data, err)
	}
}

// The watcher picks a tool summary by directory. Without the owner it read it from, or with
// another conversation as owner, the state is kept and the summary is not sent.
func TestPhoneWatcherSummaryNeedsItsOwner(t *testing.T) {
	tmuxTestServer(t, "ptln-review-stale-watcher")
	openTagged(t, Spec{Engine: "codex", Key: "shared", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "codex:shared")
	for _, owner := range []string{"", "codex:hidden"} {
		saveWatcherState(watcherState{Activity: map[string]memberActivity{"shared": {State: "working", Doing: "excluded-sample", Owner: owner}}})
		data, err := remoteSnapshot("sessions", "focus")
		if err != nil {
			t.Fatal(err)
		}
		rows := data.([]map[string]string)
		if len(rows) != 1 || rows[0]["lastLine"] != "" || rows[0]["state"] != "working" {
			t.Fatal(owner, rows)
		}
	}
}

func TestPhoneAccessPreservesMailboxPolicyAndRetry(t *testing.T) {
	tmuxTestServer(t, "ptln-review-policy-retry")
	store, phone := remoteInputFixture(t)
	settings, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.RemoteExcluded = []string{"codex:chosen"}
	if err := writeSettings(settings); err != nil {
		t.Fatal(err)
	}
	// The mailbox follows remote_included; the old list is never read or written by on and off.
	for _, verb := range []string{"on", "off", "on", "off"} {
		if err := remoteAccess([]string{verb, "codex:chosen"}, io.Discard); err != nil {
			t.Fatal(err)
		}
		s, err := loadSettings()
		if err != nil || !slices.Equal(s.RemoteExcluded, []string{"codex:chosen"}) || slices.Contains(s.RemoteIncluded, "codex:chosen") != (verb == "on") {
			t.Fatal(verb, s, err)
		}
	}
	now := time.Now()
	m := remote.Message{Type: "chat_limit", ID: "cached", Data: map[string]int{"limit": 20}}
	first := store.handle(phone, m, now)
	if first.Status != "ok" {
		t.Fatal(first)
	}
	store.phones[phone].tokens = 0
	if got := store.handle(phone, m, now); got.Status != first.Status || got.Reason != first.Reason {
		t.Fatal(got)
	}
}

func TestPhoneSessionOpenPreservesAmbiguityRefusal(t *testing.T) {
	tmuxTestServer(t, "ptln-review-open-ambiguity")
	store, phone := remoteInputFixture(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	s := aiSession{ID: "duplicate", Tool: "codex", resumeDir: dir, resumeArgv: []string{bin, "resume", "duplicate"}}
	saveLauncherCache([]aiSession{s})
	for i := 0; i < 2; i++ {
		openTagged(t, Spec{Engine: "codex", Key: s.ID, Argv: []string{"sleep", "60"}})
	}
	chooseRemoteAccess(t, "codex:duplicate")
	result := store.handle(phone, remote.Message{Type: "session_open", ID: "ambiguous", Data: map[string]string{"key": s.ID, "engine": s.Tool}}, time.Now())
	if result.Status != "refused" || result.Data != nil || !strings.Contains(result.Reason, "ambiguous conversation identity; inspect with ptln remote access") {
		t.Fatal(result)
	}
}
