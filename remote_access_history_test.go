package main

import (
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneHistoryForKnownConversation(t *testing.T) {
	tmuxTestServer(t, "ptln-review-known-history")
	pane := openTagged(t, Spec{Engine: "codex", Key: "known", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "codex:known")
	if b, err := tmuxCmd("respawn-pane", "-k", "-t", pane, "sh", "-c", "for n in $(seq 1 300); do echo history-$n; done; exec sleep 60").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	deadline := time.Now().Add(time.Second)
	for {
		b, _ := tmuxCmd("capture-pane", "-p", "-t", pane).Output()
		if strings.Contains(string(b), "history-300") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in history missing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	status, reason, data := remoteTerminalHistory(remote.Message{Type: "terminal_history", Pane: pane})
	if status != "ok" {
		t.Fatal(status, reason)
	}
	row := data.(map[string]any)
	if !strings.Contains(row["ansi"].(string), "history-1\n") || !strings.Contains(row["ansi"].(string), "history-300") || row["columns"].(int) <= 0 {
		t.Fatal(data)
	}
}
