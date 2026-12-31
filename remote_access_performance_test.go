package main

import (
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneSnapshotChecksShellIdentityAroundActivity(t *testing.T) {
	tmuxTestServer(t, "ptln-review-inventory-probes")
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	processes := map[string][]agentProcess{}
	for _, key := range []string{"terminal:first", "terminal:second", "terminal:third"} {
		pane := openTagged(t, Spec{Key: key, Argv: []string{"bash"}})
		chooseRemoteAccess(t, key)
		b, err := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}\t#{pane_tty}").Output()
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(string(b))
		processes[f[1]] = parseAgentProcesses(f[0] + " 0 1 1 Sun Nov 1 12:00:00 2026 bash\n")
	}
	probes := 0
	readAgentProcesses = func(tty string) ([]agentProcess, error) { probes++; return processes[tty], nil }
	rows, err := remoteSnapshot("sessions", "focus")
	if err != nil || len(rows.([]map[string]string)) != 3 || probes != 6 {
		t.Fatal(rows, err, probes)
	}
}

func TestPhoneRateLimitPrecedesProcessInspection(t *testing.T) {
	tmuxTestServer(t, "ptln-review-rate-limit")
	store, phone := remoteInputFixture(t)
	now := time.Now()
	if r := store.handle(phone, remote.Message{Type: "chat_limit", ID: "initial", Data: map[string]int{"limit": 20}}, now); r.Status != "ok" {
		t.Fatal(r)
	}
	h := store.phones[phone]
	h.tokens = 0
	h.chunkTokens = 0
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	readAgentProcesses = func(string) ([]agentProcess, error) {
		t.Fatal("rate-limited request inspected processes")
		return nil, nil
	}
	for _, kind := range []string{"input", "upload_chunk"} {
		r := store.handle(phone, remote.Message{Type: kind, ID: kind, Pane: "%0"}, now)
		if r.Status != "refused" || !strings.Contains(r.Reason, "rate limit") {
			t.Fatal(r)
		}
		if _, ok := h.results[kind]; ok {
			t.Fatal("cached rate refusal")
		}
	}
}

// An included session keeps the watcher's sample, as before access was chosen per
// session; a session that is not included gets no row and so no sample.
func TestPhoneWatcherActivityKeptForIncludedSession(t *testing.T) {
	tmuxTestServer(t, "ptln-review-watcher-owner")
	pane := openTagged(t, Spec{Engine: "codex", Key: "unique", Argv: []string{"sleep", "60"}})
	openTagged(t, Spec{Engine: "codex", Key: "other", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "codex:unique")
	saveWatcherState(watcherState{Activity: map[string]memberActivity{
		"unique": {State: "working", Doing: "watcher-owned-text", Owner: "codex:unique"},
		"other":  {State: "working", Doing: "other-text", Owner: "codex:other"},
	}})
	data, err := remoteSnapshot("sessions", "focus")
	if err != nil {
		t.Fatal(err)
	}
	rows := data.([]map[string]string)
	if len(rows) != 1 || rows[0]["pane"] != pane || rows[0]["state"] != "working" || rows[0]["lastLine"] != "watcher-owned-text" {
		t.Fatal(rows)
	}
}
