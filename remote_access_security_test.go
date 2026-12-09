package main

import (
	"encoding/json"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/remote"
)

func splitPane(t *testing.T, beside string) string {
	t.Helper()
	out, err := tmuxCmd("split-window", "-d", "-P", "-F", "#{pane_id}", "-t", beside, "sleep", "60").CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	return strings.TrimSpace(string(out))
}

// A window's name is built from every pane's label, so it must never title a row: an included
// shell split beside a conversation that is not included would carry that conversation's label.
func TestPhoneTitleIsThePanesOwn(t *testing.T) {
	tmuxTestServer(t, "ptln-security-title")
	_, phone := remoteInputFixture(t)
	hidden := openTagged(t, Spec{Engine: "claude", Key: "11111111-1111-1111-1111-111111111111", Label: "HIDDEN-PROJECT-TITLE", Argv: []string{"sleep", "60"}})
	split := splitPane(t, hidden)
	tmuxRenameForPanes(windowOf(t, hidden))
	if name, _ := tmuxCmd("display-message", "-p", "-t", split, "#{window_name}").Output(); !strings.Contains(string(name), "HIDDEN-PROJECT-TITLE") {
		t.Fatal("fixture: the window is not named after the neighbour", string(name))
	}
	chooseRemoteAccess(t, "terminal:"+split)
	labelled := openTagged(t, Spec{Engine: "codex", Key: "own", Label: "own label", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "codex:own")
	titles := map[string]string{}
	for _, r := range phoneAccessWire(t, phone)(remote.Message{Type: "sub", ID: "list", Pane: "sessions", Mode: "focus"}) {
		if r.Type != "sessions" {
			continue
		}
		if raw, _ := json.Marshal(r); strings.Contains(string(raw), "HIDDEN") {
			t.Fatal("the neighbour's label reached the phone", string(raw))
		}
		for _, row := range r.Data.([]any) {
			titles[row.(map[string]any)["pane"].(string)] = row.(map[string]any)["title"].(string)
			if _, sent := row.(map[string]any)["folder"]; sent {
				t.Fatal("folder path sent to the phone", row)
			}
		}
	}
	// Its own engine and folder name for the shell; its own recorded label for the conversation.
	if len(titles) != 2 || !strings.HasPrefix(titles[split], "shell · ") || titles[labelled] != "own label" {
		t.Fatal(titles)
	}
	if _, err := remoteSnapshot(hidden, "focus"); err == nil {
		t.Fatal("hidden pane captured")
	}
}

// Where exact process arguments cannot be read (every system but Linux), an engine started by
// hand in a shell is refused, and the refusal says why and what to do instead.
func TestPhoneUnidentifiedEngineRefusal(t *testing.T) {
	tmuxTestServer(t, "ptln-security-platform")
	pane := openTagged(t, Spec{Key: "terminal:hand", Argv: []string{"bash"}})
	chooseRemoteAccess(t, "terminal:hand", "claude:11111111-1111-1111-1111-111111111111")
	out, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	if err != nil {
		t.Fatal(err)
	}
	root := strings.TrimSpace(string(out))
	previous := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = previous })
	for unavailable, want := range map[bool]string{
		true:  "session " + pane + " refused: on this system Partyline cannot identify an engine it did not start; start the session with Partyline; inspect with ptln remote access",
		false: "session " + pane + " refused: Partyline cannot identify the engine running in this shell; start the session with Partyline; inspect with ptln remote access",
	} {
		processes := parseAgentProcesses(root + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + root + " 2 2 Sun Nov 1 12:00:01 2026 claude\n")
		// What ps shows is not proof where the exact arguments are unreadable.
		processes[1].argv = []string{"claude", "--resume", "11111111-1111-1111-1111-111111111111"}
		processes[1].identityUnavailable = unavailable
		if !unavailable {
			processes[1].argv = []string{"claude"}
		}
		readAgentProcesses = func(string) ([]agentProcess, error) { return processes, nil }
		for _, read := range []error{remotePaneAccess(pane), remoteTopicAccess(pane)} {
			if read == nil || read.Error() != want {
				t.Fatal(unavailable, read)
			}
		}
	}
}

// /resume or /clear inside an included pane moves it to another conversation. Once the engine's
// own hook has reported that, the pane's screen, history and live stream are refused until the
// hook reports the recorded conversation again.
func TestPhonePaneMovedToAnotherConversation(t *testing.T) {
	tmuxTestServer(t, "ptln-security-moved")
	recorded, other := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	pane := openTagged(t, Spec{Engine: "claude", Key: recorded, Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "claude:"+recorded)
	t.Setenv("TMUX_PANE", pane)
	pid, engine := hookPane, hookEnginePid
	t.Cleanup(func() { hookPane, hookEnginePid = pid, engine })
	hookPane = func() (Spec, int, bool) { return Spec{Key: recorded}, 7, true }
	reads := func() []error {
		_, screen := remoteSnapshot(pane, "focus")
		_, live := captureLiveScreen(pane)
		status, reason, _ := remoteTerminalHistory(remote.Message{Type: "terminal_history", Pane: pane})
		var history error
		if status != "ok" {
			history = remoteRefuse("history", reason, "")
		}
		return []error{screen, live, history}
	}
	// A claude nested inside the pane's session is not the pane's engine: nothing is recorded.
	hookEnginePid = func() int { return 8 }
	remoteNoteHookSession(other)
	for _, err := range reads() {
		if err != nil {
			t.Fatal("a nested engine moved the pane", err)
		}
	}
	hookEnginePid = func() int { return 7 }
	remoteNoteHookSession(other)
	for i, err := range reads() {
		if err == nil || !strings.Contains(err.Error(), "its conversation changed since it was recorded") || strings.Contains(err.Error(), other) {
			t.Fatal(i, err)
		}
	}
	remoteNoteHookSession(recorded)
	for _, err := range reads() {
		if err != nil {
			t.Fatal("not re-confirmed", err)
		}
	}
}

// After a tmux restart pane ids start again: a finished contractor's record can name the pane a
// new contractor now runs in. Only the running one counts.
func TestPhoneContractorIgnoresFinishedRecords(t *testing.T) {
	tmuxTestServer(t, "ptln-security-stale-contractor")
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", contractorSession(), "-n", "abc002", "sleep", "60").Output()
	if err != nil {
		t.Fatal(err)
	}
	pane := strings.TrimSpace(string(out))
	for _, c := range []*contractor{
		{ID: "abc001", State: "done", Parent: "codex:stranger", Window: windowOf(t, pane), Pane: pane},
		{ID: "abc002", State: "running", Parent: "codex:owner", Window: windowOf(t, pane), Pane: pane},
	} {
		if err := c.save(); err != nil {
			t.Fatal(err)
		}
	}
	chooseRemoteAccess(t, "loops", "codex:owner")
	if id, err := remoteScreenIdentity(pane); err != nil || id != "contractor:abc002:codex:owner" {
		t.Fatal(id, err)
	}
	// With no running record the pane has none at all.
	if err := (&contractor{ID: "abc002", State: "done", Parent: "codex:owner", Window: windowOf(t, pane), Pane: pane}).save(); err != nil {
		t.Fatal(err)
	}
	if _, err := remoteScreenIdentity(pane); err == nil || !strings.Contains(err.Error(), "no pane record") {
		t.Fatal(err)
	}
}
