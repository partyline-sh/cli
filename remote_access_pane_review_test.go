package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneUpgradeWindowTagsCannotAuthorizeSibling(t *testing.T) {
	tmuxTestServer(t, "ptln-review-window-tags")
	_, phone := remoteInputFixture(t)
	pane := openTagged(t, Spec{Engine: "codex", Key: "chosen", Argv: []string{"sleep", "60"}})
	window := windowOf(t, pane)
	spec, _ := json.Marshal(Spec{Engine: "codex", Key: "chosen", Argv: []string{"sleep", "60"}})
	for option, value := range map[string]string{"@ptln_key": "chosen", "@ptln_spec": base64.StdEncoding.EncodeToString(spec)} {
		if err := tmuxCmd("set-option", "-w", "-t", window, option, value).Run(); err != nil {
			t.Fatal(err)
		}
	}
	out, err := tmuxCmd("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", pane, "sleep", "60").Output()
	if err != nil {
		t.Fatal(err)
	}
	sibling := strings.TrimSpace(string(out))
	chooseRemoteAccess(t, "codex:chosen")
	// A real included pane still works; its untagged sibling cannot inherit access.
	if _, err := remoteScreenIdentity(pane); err != nil {
		t.Fatal(err)
	}
	assertPhonePaneRefused(t, phone, sibling)
	if _, _, direct, err := remoteDirectUploadIdentity(sibling); direct && err == nil {
		t.Fatal("inherited upload identity")
	}
	// Legacy window tags alone also cannot authorize the original pane.
	for _, option := range []string{"@ptln_key", "@ptln_spec"} {
		if err := tmuxCmd("set-option", "-p", "-u", "-t", pane, option).Run(); err != nil {
			t.Fatal(err)
		}
	}
	assertPhonePaneRefused(t, phone, pane)
}

func TestPhoneContractorCaptureRequiresExactSavedPane(t *testing.T) {
	tmuxTestServer(t, "ptln-review-contractor-pane")
	_, phone := remoteInputFixture(t)
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", contractorSession(), "-n", "abc001", "sleep", "60").Output()
	if err != nil {
		t.Fatal(err)
	}
	pane := strings.TrimSpace(string(out))
	c := &contractor{ID: "abc001", State: "running", Parent: "codex:owner", Window: windowOf(t, pane), Pane: pane}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	chooseRemoteAccess(t, "loops", "codex:owner")
	if _, err := remoteSnapshot(pane, "focus"); err != nil {
		t.Fatal(err)
	}
	out, err = tmuxCmd("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", pane, "sleep", "60").Output()
	if err != nil {
		t.Fatal(err)
	}
	assertPhonePaneRefused(t, phone, strings.TrimSpace(string(out)))
	c.Pane = ""
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	assertPhonePaneRefused(t, phone, pane)
}

func assertPhonePaneRefused(t *testing.T, phone, pane string) {
	t.Helper()
	call := phoneAccessWire(t, phone)
	for _, m := range []remote.Message{
		{Type: "sub", ID: "screen", Pane: pane, Mode: "focus"},
		{Type: "terminal_history", ID: "history", Pane: pane},
		{Type: "live_open", ID: "live", Pane: pane},
		{Type: "upload_begin", ID: "upload", Pane: pane, Data: map[string]any{"uploadId": "x", "size": 1}},
	} {
		found := false
		for _, r := range call(m) {
			if r.ID != m.ID {
				continue
			}
			found = true
			if r.Status != "refused" || r.Data != nil || !strings.Contains(r.Reason, "ptln remote access") {
				t.Fatal(r)
			}
			if m.Type == "sub" && r.Type != "sub_result" {
				t.Fatal(r)
			}
		}
		if !found {
			t.Fatal("missing refusal", m)
		}
	}
}

// Clients installed before access was chosen per session send uploads with no pane.
func TestPhoneUploadWithoutPaneFollowsIncludedSessions(t *testing.T) {
	tmuxTestServer(t, "ptln-review-legacy-upload")
	_, phone := remoteInputFixture(t)
	hidden := openTagged(t, Spec{Engine: "codex", Key: "hidden", Argv: []string{"sleep", "60"}})
	call := phoneAccessWire(t, phone)
	sum := sha256.Sum256([]byte("x"))
	begin := func(id, pane string) remote.Message {
		m := remote.Message{Type: "upload_begin", ID: id, Pane: pane, Data: map[string]any{"uploadId": id, "name": "old.txt", "size": 1, "sha256": hex.EncodeToString(sum[:])}}
		for _, r := range call(m) {
			if r.ID == id {
				return r
			}
		}
		t.Fatal("no answer", id)
		return m
	}
	// Nothing is included: the switches chat, loops and jobs are not sessions.
	want := "upload_begin refused: this client names no session for its upload and no included session is open; inspect with ptln remote access"
	if r := begin("none", ""); r.Status != "refused" || r.Data != nil || r.Reason != want {
		t.Fatal(r)
	}
	// A grant whose session is not open in any pane does not count, whatever is in the list.
	chooseRemoteAccess(t, "codex:chosen")
	if err := updateRemoteInclusions(func(ids []string) []string { return append(ids, "terminal:closed-long-ago") }); err != nil {
		t.Fatal(err)
	}
	if r := begin("stale", ""); r.Status != "refused" || r.Reason != want {
		t.Fatal(r)
	}
	openTagged(t, Spec{Engine: "codex", Key: "chosen", Argv: []string{"sleep", "60"}})
	if r := begin("old", ""); r.Status != "ok" {
		t.Fatal(r)
	}
	phoneWireOK(t, call, remote.Message{Type: "upload_chunk", ID: "old-chunk", Data: map[string]any{"uploadId": "old", "index": 0, "bytes": base64.StdEncoding.EncodeToString([]byte("x"))}})
	done := phoneWireOK(t, call, remote.Message{Type: "upload_finish", ID: "old-finish", Data: map[string]string{"uploadId": "old"}})
	if string(mustReadPhoneFile(t, done.Data.(map[string]any)["path"].(string))) != "x" {
		t.Fatal(done)
	}
	// A message that names a pane is held to that pane, whatever else is included.
	if r := begin("named", hidden); r.Status != "refused" || r.Reason != "upload_begin: session "+hidden+" refused: phone access is off for this session; inspect with ptln remote access" {
		t.Fatal(r)
	}
	// An upload begun without a pane cannot be continued under one, or the reverse.
	if r := begin("mixed", ""); r.Status != "ok" {
		t.Fatal(r)
	}
	chooseRemoteAccess(t, "codex:hidden")
	for _, r := range call(remote.Message{Type: "upload_finish", ID: "mixed-finish", Pane: hidden, Data: map[string]string{"uploadId": "mixed"}}) {
		if r.ID == "mixed-finish" && (r.Status != "refused" || !strings.Contains(r.Reason, "session binding changed")) {
			t.Fatal(r)
		}
	}
}

func TestPhoneCaptureRefusalAfterSubscriptionIsReported(t *testing.T) {
	tmuxTestServer(t, "ptln-review-capture-race")
	_, phone := remoteInputFixture(t)
	pane := openTagged(t, Spec{Key: "terminal:race", Argv: []string{"bash"}})
	chooseRemoteAccess(t, "terminal:race")
	// Complete the handshake before arranging the ownership change.
	call := phoneAccessWire(t, phone)
	call()
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSpace(string(out))
	previous := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = previous })
	// The pane's processes as ps lists them, not ps itself: the real one has 500ms, and on a
	// loaded machine a probe that missed it was a temporary refusal, which Collect skips until
	// the next batch, so this one batch carried no refusal and the test failed.
	processes := parseAgentProcesses(root + " 0 " + root + " " + root + " Sun Nov 1 12:00:00 2026 sleep 300\n")
	probes := 0
	readAgentProcesses = func(string) ([]agentProcess, error) {
		probes++
		if probes == 3 {
			if err := updateRemoteInclusions(func([]string) []string { return nil }); err != nil {
				t.Fatal(err)
			}
		}
		return processes, nil
	}
	results := call(remote.Message{Type: "sub", ID: "race", Pane: pane, Mode: "focus"})
	for _, r := range results {
		if r.Type == "sub_result" && r.Pane == pane && r.Status == "refused" && r.Data == nil && r.Reason == "session "+pane+" refused: phone access is off for this session; inspect with ptln remote access" {
			if !strings.Contains(phoneRefusalLog(t), "phone access is off for terminal:race") {
				t.Fatal("the computer's log does not name the shell", phoneRefusalLog(t))
			}
			return
		}
	}
	t.Fatal("permanent snapshot refusal was dropped", results, probes)
}

func TestPhoneDetectedScreenRequiresShellChoice(t *testing.T) {
	tmuxTestServer(t, "ptln-review-detected-screen")
	_, phone := remoteInputFixture(t)
	pane := openTagged(t, Spec{Key: "terminal:detected", Argv: []string{"bash"}})
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSpace(string(out))
	previous := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = previous })
	processes := parseAgentProcesses(root + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + root + " 2 2 Sun Nov 1 12:00:01 2026 claude\n")
	id := "11111111-1111-1111-1111-111111111111"
	processes[1].argv = []string{"claude", "--resume", id}
	readAgentProcesses = func(string) ([]agentProcess, error) { return processes, nil }
	chooseRemoteAccess(t, "claude:"+id)
	call := phoneAccessWire(t, phone)
	messages := call(remote.Message{Type: "sub", ID: "raw", Pane: pane, Mode: "focus"})
	found := false
	for _, r := range messages {
		if r.ID != "raw" {
			continue
		}
		found = true
		if r.Type != "sub_result" || r.Status != "refused" || r.Data != nil || r.Reason != "session "+pane+" refused: phone access is off for this shell's screen; inspect with ptln remote access" || !strings.Contains(phoneRefusalLog(t), "its shell terminal:detected is not") {
			t.Fatal(r)
		}
	}
	if !found {
		t.Fatal(messages)
	}
	chooseRemoteAccess(t, "terminal:detected")
	if _, err := remoteScreenIdentity(pane); err != nil {
		t.Fatal(err)
	}
}
