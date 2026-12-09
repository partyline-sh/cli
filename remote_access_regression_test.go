package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneAccessFreshIdentityAcrossCapture(t *testing.T) {
	tmuxTestServer(t, "ptln-test-access-fresh")
	pane, _ := remoteInputRecorder(t, true)
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	// Use the actual pane's parent PID so foreground detection has a rooted tree.
	b, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	shell := parseAgentProcesses(strings.TrimSpace(string(b)) + " 0 1 1 Sun Nov 1 12:00:00 2026 bash\n")
	readAgentProcesses = func(string) ([]agentProcess, error) { return shell, nil }
	for _, row := range remoteSessionInventory() {
		if row["pane"] == pane && remoteRowID(row) == "" {
			t.Fatal(row)
		}
	}
	before, err := remoteCaptureIdentity(pane)
	if err != nil {
		t.Fatal(err)
	}
	// A cached negative observation must not hide a newly started excluded agent.
	meta, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}\t#{pane_tty}").Output()
	fields := strings.Fields(string(meta))
	if _, err := snapshotPaneAgent(fields[0], fields[1]); err != nil {
		t.Fatal(err)
	}
	readAgentProcesses = func(string) ([]agentProcess, error) {
		p := parseAgentProcesses(strings.TrimSpace(string(b)) + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + strings.TrimSpace(string(b)) + " 2 2 Sun Nov 1 12:00:01 2026 claude\n")
		return p, nil
	}
	if remotePaneAccess(pane) == nil || remoteCaptureUnchanged(pane, before) == nil {
		t.Fatal("new agent inherited shell grant")
	}
	readAgentProcesses = func(string) ([]agentProcess, error) { return shell, nil }
	st, why, data := remoteTerminalHistory(remote.Message{Type: "terminal_history", Pane: pane})
	if st != "ok" || data == nil {
		t.Fatal(st, why, data)
	}
}

func TestPhoneAccessRequiresProcessNativeID(t *testing.T) {
	tmuxTestServer(t, "ptln-test-access-native")
	pane, _ := remoteInputRecorder(t, true)
	b, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	p := parseAgentProcesses(strings.TrimSpace(string(b)) + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + strings.TrimSpace(string(b)) + " 2 2 Sun Nov 1 12:00:01 2026 claude\n")
	p[1].pid = os.Getpid()
	id := "11111111-1111-1111-1111-111111111111"
	chooseRemoteAccess(t, "claude:"+id)
	// A visible history in the same directory cannot bind either concurrent process.
	saveLauncherCache([]aiSession{{Tool: "claude", ID: id, Cwd: "/same", LastActive: time.Now()}})
	readAgentProcesses = func(string) ([]agentProcess, error) { return p, nil }
	if remotePaneAccess(pane) == nil {
		t.Fatal("directory history granted access without process id")
	}
	p[1].argv = []string{"claude", "--resume", id}
	if err := remotePaneAccess(pane); err != nil {
		t.Fatal(err)
	}
}

func TestPhoneAccessUploadIdentityAndCache(t *testing.T) {
	tmuxTestServer(t, "ptln-test-access-upload-identity")
	store, route := remoteInputFixture(t)
	pane := openTagged(t, Spec{Engine: "codex", Key: "chosen", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "codex:chosen", "claude:replacement")
	uploads, _ := testUploads(t)
	uploads.paneIdentity = nil // Exercise the production cheap binding check.
	now := time.Now()
	begin := remote.Message{Type: "upload_begin", Pane: pane, Data: map[string]any{"uploadId": "bound", "name": "x", "size": 1, "sha256": strings.Repeat("0", 64)}}
	if st, why, _ := uploads.handle(route, begin, now); st != "ok" {
		t.Fatal(st, why)
	}
	tagTmuxPane(pane, Spec{Engine: "claude", Key: "replacement", Argv: []string{"sleep", "60"}})
	for _, kind := range []string{"upload_chunk", "upload_finish", "upload_cancel"} {
		if st, why, _ := uploads.handle(route, remote.Message{Type: kind, Pane: pane, Data: map[string]string{"uploadId": "bound"}}, now); st != "refused" || !strings.Contains(why, "binding changed") {
			t.Fatal(st, why)
		}
	}
	uploads.cancelAll(route)
	// A valid cached result never answers a different target or operation.
	first := remote.Message{Type: "chat_limit", ID: "reuse", Data: map[string]int{"limit": 20}}
	if r := store.handle(route, first, now); r.Status != "ok" {
		t.Fatal(r)
	}
	for _, m := range []remote.Message{{Type: "input", ID: "reuse", Pane: pane, Kind: "key", Data: "Escape"}, {Type: "session_open", ID: "reuse", Data: map[string]string{"engine": "codex", "key": "off"}}} {
		if r := store.handle(route, m, now); r.Status != "refused" || r.Data != nil {
			t.Fatal(r)
		}
	}
	if err := remoteAccess([]string{"off", "claude:replacement"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	// Close retries survive a removed pane, but cannot succeed against an
	// existing pane whose new occupant has no known identity.
	close := remote.Message{Type: "session_close", ID: "close-reuse", Pane: pane, Data: map[string]string{"key": "chosen"}}
	h := store.phones[route]
	h.results[close.ID] = remote.Message{Type: "input_result", ID: close.ID, Status: "ok"}
	h.requests[close.ID] = remoteRequestBinding(close)
	h.rules[close.ID] = remoteStableRule(close, "codex:chosen")
	tagTmuxPane(pane, Spec{Argv: []string{"sleep", "60"}})
	if r := store.handle(route, close, now); r.Status != "refused" || r.Data != nil {
		t.Fatal("unknown occupant received cached success", r)
	}

}

func TestPhoneAccessShellCreationNeedsComputerGrant(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, m := range []remote.Message{{Type: "shell_open"}, {Type: "term_open", Data: map[string]int{"columns": 80, "rows": 24}}} {
		if err := remoteRequestAccess(m); err == nil || !strings.Contains(err.Error(), "ptln remote access") {
			t.Fatal(m, err)
		}
	}
	chooseRemoteAccess(t, "terminal:new", "phone:new")
	if err := remoteRequestAccess(remote.Message{Type: "shell_open"}); err != nil {
		t.Fatal(err)
	}
	if err := remoteRequestAccess(remote.Message{Type: "term_open"}); err != nil {
		t.Fatal(err)
	}
}
