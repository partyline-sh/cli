package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPhoneWatcherSharedDirectoryCannotLabelToolOwner(t *testing.T) {
	tmuxTestServer(t, "ptln-review-watcher-directory")
	// tmux reports a pane's folder with symlinks resolved; macOS temp folders sit behind one.
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "claude")

	// bash exec -a makes ps see a stand-in engine; no engine session is started.
	if err := os.WriteFile(bin, []byte("#!/bin/bash\nexec -a claude sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var chosen string
	for _, key := range []string{"chosen", "hidden"} {
		pane := openTagged(t, Spec{Engine: "claude", Key: key, Argv: []string{"sleep", "60"}})
		if key == "chosen" {
			chosen = pane
		}
		if b, err := tmuxCmd("respawn-pane", "-k", "-c", cwd, "-t", pane, bin).CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
	}
	if err := withChatLock(func(r *chatRoom) error { r.Members = []chatMember{{Key: "chosen"}, {Key: "hidden"}}; return nil }); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", nonAlnum.ReplaceAllString(cwd, "-"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hidden.jsonl"), []byte("{}\n{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Bash\",\"input\":{\"command\":\"excluded-tool-command\"}}]}}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	samples := probeMembers()
	// The watcher reads the directory's newest transcript and records whose it was.
	if len(samples) != 2 || !strings.Contains(samples["chosen"].Doing, "excluded-tool-command") || samples["chosen"].Owner != "claude:hidden" {
		t.Fatal("fixture did not exercise directory lookup", samples)
	}
	saveWatcherState(watcherState{Activity: samples})
	chooseRemoteAccess(t, "claude:chosen")
	data, err := remoteSnapshot("sessions", "focus")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(data)
	rows := data.([]map[string]string)
	if len(rows) != 1 || rows[0]["pane"] != chosen || strings.Contains(string(raw), "excluded-tool-command") {
		t.Fatal(string(raw))
	}
}

func TestWatcherRecordsCodexSummaryOwner(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd, id := t.TempDir(), "22222222-2222-2222-2222-222222222222"
	dir := filepath.Join(os.Getenv("HOME"), ".codex", "sessions", time.Now().Format("2006/01/02"))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{"payload": map[string]string{"cwd": cwd}})
	body := string(meta) + "\n{\"payload\":{\"type\":\"function_call\",\"name\":\"stand-in-tool\"}}\n"
	if err := os.WriteFile(filepath.Join(dir, "rollout-2026-11-27T20-29-58-"+id+".jsonl"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if doing, owner := codexLastTool(cwd); doing != "using stand-in-tool" || owner != "codex:"+id {
		t.Fatal(doing, owner)
	}
}
