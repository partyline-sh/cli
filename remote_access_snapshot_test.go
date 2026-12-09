package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/klauspost/compress/zstd"
	"os"
	"partyline.sh/partyline/internal/jobs"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func testPhoneAccessSnapshots(t *testing.T) {
	tmuxTestServer(t, "ptln-test-access-snapshots")
	chosen := openTagged(t, Spec{Key: "chosen", Label: "public title", Engine: "codex", Argv: []string{"sleep", "60"}})
	hidden := openTagged(t, Spec{Key: "hidden", Label: "hidden-title", Engine: "claude", Argv: []string{"sleep", "60"}})
	for pane, text := range map[string]string{chosen: "public-screen", hidden: "hidden-screen"} {
		if out, err := tmuxCmd("respawn-pane", "-k", "-t", pane, "sh", "-c", "echo "+text+"; sleep 60").CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	_, route := remoteInputFixture(t)
	for _, c := range []*contractor{
		{ID: "abc001", Parent: "codex:chosen", Title: "public-contractor", Result: "public-result"},
		{ID: "abc002", Parent: "claude:hidden", Title: "hidden-contractor", Result: "hidden-result"},
		{ID: "abc003", Title: "unknown-owner"},
		{ID: "abc004", Parent: "pane:" + chosen, Title: "reusable-pane-owner"},
	} {
		if err := c.save(); err != nil {
			t.Fatal(err)
		}
	}
	run := &loopRun{ID: "abc123", State: loopAwaiting, Note: "gate-title"}
	if err := run.save(loopEvent{}); err != nil {
		t.Fatal(err)
	}
	chatRaw, _ := json.Marshal(chatMessage{Seq: 1, Text: "room-content"})
	if err := os.MkdirAll(chatDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chatLogPath(), append(chatRaw, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	jobStore, err := jobs.DefaultStore()
	jobsTestOK(t, err)
	actions := newJobsActions(home, jobStore, nil)
	jobsTestOK(t, actions.Save(jobsTestRepo(t), jobsTestJob("scheduled-content"), jobsTestCoord()))
	rows, err := actions.Rows()
	jobsTestOK(t, err)
	job := jobs.Run{ID: "access-fixture", JobID: rows[0].Def.ID(), State: jobs.Running, Started: time.Now(), Result: &jobs.Result{Summary: "job-content"}}
	jobsTestOK(t, jobStore.Prepare(&job))
	jobsTestOK(t, jobStore.Save(job))
	ownerRun := &loopRun{ID: "abc124", State: loopAwaiting, SessionEngine: "codex", Session: []string{"pane:" + chosen, "chosen"}}
	if err := ownerRun.save(loopEvent{}); err != nil {
		t.Fatal(err)
	}
	owned := &contractor{ID: "abc005", Loop: ownerRun.ID, Parent: "pane:" + chosen, Title: "loop-owned-contractor"}
	if err := owned.save(); err != nil {
		t.Fatal(err)
	}
	saveLauncherCache([]aiSession{{ID: "chosen", Tool: "codex", Title: "public-saved"}, {ID: "hidden", Tool: "claude", Title: "hidden-saved"}})
	if err := updateRemoteInclusions(func([]string) []string { return nil }); err != nil {
		t.Fatal(err)
	}
	call := phoneAccessWire(t, route)
	subs := []remote.Message{}
	for _, topic := range []string{"sessions", "board", "contractors", "chat", "gates", "jobs", chosen, hidden, "transcript:" + hidden, "unknown"} {
		subs = append(subs, remote.Message{Type: "sub", Pane: topic, Mode: "focus"})
	}
	messages := call(subs...)
	for i := 0; i < 6; i++ {
		messages = append(messages, call()...)
	}
	assertPhoneScreenFrames(t, messages, "", hidden)
	raw, _ := json.Marshal(messages)
	for _, secret := range []string{"hidden-title", "hidden-screen", "hidden-contractor", "hidden-result", "unknown-owner", "reusable-pane-owner", "gate-title", "loop-owned-contractor", "room-content", "job-content", "scheduled-content", "public title", "public-contractor"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("all-off disclosed", secret, string(raw))
		}
	}
	for _, topic := range []string{"board", "contractors", "chat", "gates", "jobs", hidden, "transcript:" + hidden, "unknown"} {
		data, err := remoteSnapshot(topic, "focus")
		if err == nil || data != nil || !strings.Contains(err.Error(), "ptln remote access") {
			t.Fatal(topic, data, err)
		}
	}
	chooseRemoteAccess(t, "codex:chosen", "loops", "chat", "jobs")
	messages = call(append(subs, remote.Message{Type: "session_list", ID: "saved-list"})...)
	// Command results precede snapshots; collect the remaining pending snapshots too.
	for i := 0; i < 6; i++ {
		messages = append(messages, call()...)
	}
	assertPhoneScreenFrames(t, messages, chosen, hidden)
	raw, _ = json.Marshal(messages)
	for _, secret := range []string{"hidden-title", "hidden-screen", "hidden-contractor", "hidden-result", "unknown-owner", "reusable-pane-owner", "hidden-saved"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("mixed access disclosed", secret, string(raw))
		}
	}
	for _, public := range []string{"public title", "public-contractor", "loop-owned-contractor", "public-result", "gate-title", "public-saved", "room-content", "job-content", "scheduled-content"} {
		if !strings.Contains(string(raw), public) {
			t.Fatal("missing included content", public, string(raw))
		}
	}
	inventory, err := remoteSnapshot("sessions", "focus")
	if err != nil || len(inventory.([]map[string]string)) != 1 {
		t.Fatal(inventory, err)
	}
	data, err := remoteSnapshot(chosen, "focus")
	if err != nil || !strings.Contains(fmt.Sprint(data), "public-screen") {
		t.Fatal(data, err)
	}
	// No chosen setting is inferred from reading a list or trying to open a hidden session.
	if remoteRequire("claude:hidden", "test") == nil {
		t.Fatal("phone granted itself access")
	}
}

// Screen frames are compressed: inspecting serialized JSON cannot check their text.
func assertPhoneScreenFrames(t *testing.T, messages []remote.Message, chosen, hidden string) {
	t.Helper()
	dec, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	found := false
	for _, m := range messages {
		if m.Type != "out" {
			continue
		}
		if chosen == "" || m.Pane == hidden || m.Pane != chosen {
			t.Fatal("unauthorized out frame", m.Pane)
		}
		raw, err := base64.StdEncoding.DecodeString(m.Data.(string))
		if err != nil {
			t.Fatal(err)
		}
		text, err := dec.DecodeAll(raw, nil)
		if err != nil || m.Encoding != "zstd" || !strings.Contains(string(text), "public-screen") || strings.Contains(string(text), "hidden-screen") {
			t.Fatal(string(text), err)
		}
		found = true
	}
	if chosen != "" && !found {
		t.Fatal("missing chosen screen frame")
	}
}
