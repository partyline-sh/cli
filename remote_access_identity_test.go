package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneConcurrentAgentsCannotBorrowVisibleHistory(t *testing.T) {
	tmuxTestServer(t, "ptln-test-native-concurrent")
	cwd := t.TempDir()
	id := "11111111-1111-1111-1111-111111111111"
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "standin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Truncate(time.Second)
	text := fmt.Sprintf("{\"type\":\"user\",\"timestamp\":%q,\"cwd\":%q,\"message\":{\"content\":\"private history\"}}\n", started.Format(time.RFC3339), cwd)
	if err := os.WriteFile(filepath.Join(dir, id+".jsonl"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	chooseRemoteAccess(t, "claude:"+id)
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	byTTY := map[string][]agentProcess{}
	var panes []string
	for i := 0; i < 2; i++ {
		pane := openTagged(t, Spec{Key: fmt.Sprintf("terminal:standin-%d", i), Argv: []string{"sleep", "60"}})
		panes = append(panes, pane)
		b, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}\t#{pane_tty}").Output()
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(string(b))
		cmd := exec.Command("sleep", "60")
		cmd.Dir = cwd
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		p := parseAgentProcesses(f[0] + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + f[0] + " 2 2 Sun Nov 1 12:00:01 2026 claude\n")
		p[1].pid = cmd.Process.Pid
		p[1].started = started
		byTTY[f[1]] = p
	}
	readAgentProcesses = func(tty string) ([]agentProcess, error) { return byTTY[tty], nil }
	// Only one history is visible, but neither process has a native ID in argv.
	for _, pane := range panes {
		if remotePaneAccess(pane) == nil {
			t.Fatal("agent borrowed visible history", pane)
		}
	}
}

func TestPhoneSessionKeysAreEngineQualified(t *testing.T) {
	tmuxTestServer(t, "ptln-test-access-engines")
	_, phone := remoteInputFixture(t)
	first := openTagged(t, Spec{Engine: "claude", Key: "shared", Argv: []string{"sleep", "60"}})
	second := openTagged(t, Spec{Engine: "codex", Key: "shared", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "claude:shared")
	saveWatcherState(watcherState{Activity: map[string]memberActivity{"shared": {State: "working", Doing: "excluded-engine-text"}}})
	inventory, err := remoteSnapshot("sessions", "focus")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range inventory.([]map[string]string) {
		if strings.Contains(row["lastLine"], "excluded-engine-text") {
			t.Fatal("bare watcher key leaked text", row)
		}
	}
	saveLLMMeta(map[string]sessMeta{"shared": {Name: "excluded-title", CwdOverride: t.TempDir()}})
	saveLauncherCache([]aiSession{{Tool: "claude", ID: "shared", Title: "included-title", Cwd: "/included-project"}, {Tool: "codex", ID: "shared", Title: "excluded-title", Cwd: "/excluded-project"}})
	st, why, data := remoteSessionControl(phone, remote.Message{Type: "session_list"}, time.Now())
	if st != "ok" {
		t.Fatal(st, why)
	}
	rows := data.(remoteSavedPage).Sessions
	if len(rows) != 1 || rows[0].Engine != "claude" || rows[0].Pane != first || rows[0].Pane == second || rows[0].Title != "included-title" || rows[0].Project != "/included-project" {
		t.Fatal(rows)
	}
	st, why, data = remoteSessionControl(phone, remote.Message{Type: "session_open", Data: map[string]string{"engine": "claude", "key": "shared"}}, time.Now())
	if st != "ok" || data.(map[string]string)["pane"] != first {
		t.Fatal(st, why, data)
	}
	if got, err := tmuxMergePhone([]Spec{{Engine: "claude", Key: "shared", Argv: []string{"sleep", "60"}}}); err != nil || got != first {
		t.Fatal(got, err)
	}
	_ = openTagged(t, Spec{Engine: "claude", Key: "shared", Argv: []string{"sleep", "60"}})
	unique := openTagged(t, Spec{Engine: "codex", Key: "unique", Argv: []string{"sleep", "60"}})
	if got, err := tmuxMergePhone([]Spec{{Engine: "codex", Key: "unique", Argv: []string{"sleep", "60"}}}); err != nil || got != unique {
		t.Fatal("unrelated duplicate blocked unique conversation", got, err)
	}
	if _, err := tmuxMergePhone([]Spec{{Engine: "claude", Key: "shared", Argv: []string{"sleep", "60"}}}); err == nil {
		t.Fatal("ambiguous pane accepted")
	}
}
