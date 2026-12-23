package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

// Valid included requests travel through the same encrypted dispatch as refusals.
func TestPhoneIncludedRequestDispatch(t *testing.T) {
	tmuxTestServer(t, "ptln-review-included-dispatch")
	_, phone := remoteInputFixture(t)
	shell := openTagged(t, Spec{Key: "terminal:dispatch", Argv: []string{"bash", "--noprofile", "--norc", "-i"}})
	if err := tmuxCmd("respawn-pane", "-k", "-t", shell, "bash", "--noprofile", "--norc", "-i").Run(); err != nil {
		t.Fatal(err)
	}
	chooseRemoteAccess(t, "terminal:dispatch", "chat", "loops", "jobs")
	call := phoneAccessWire(t, phone)
	send := func(m remote.Message) remote.Message { return phoneWireOK(t, call, m) }
	for _, m := range []remote.Message{
		{Type: "input", ID: "key", Pane: shell, Kind: "key", Data: "Escape"},
		{Type: "terminal_history", ID: "history", Pane: shell},
		{Type: "resize", ID: "resize", Pane: shell, Data: map[string]any{"mode": "phone", "columns": 80, "rows": 24}},
		{Type: "chat_send", ID: "send", Text: "wire-chat-text"},
		{Type: "chat_limit", ID: "limit", Data: map[string]int{"limit": 20}},
		{Type: "chat_cursor", ID: "cursor", Data: map[string]int{"seq": 0}},
	} {
		send(m)
	}
	if !strings.Contains(string(mustReadPhoneFile(t, chatLogPath())), "wire-chat-text") {
		t.Fatal("chat not written")
	}
	opened := send(remote.Message{Type: "live_open", ID: "live", Pane: shell})
	token := opened.Data.(map[string]any)["token"].(string)
	for _, m := range []remote.Message{
		{Type: "live_input", ID: token, Pane: shell, Revision: 1, Kind: "key", Data: "C-c"},
		{Type: "live_ping", ID: token, Pane: shell},
		{Type: "live_close", ID: token, Pane: shell},
	} {
		send(m)
	}
	sum := sha256.Sum256([]byte("x"))
	for _, id := range []string{"finish", "cancel"} {
		send(remote.Message{Type: "upload_begin", ID: "begin-" + id, Pane: shell, Data: map[string]any{"uploadId": id, "name": "wire.txt", "size": 1, "sha256": hex.EncodeToString(sum[:])}})
		if id == "cancel" {
			send(remote.Message{Type: "upload_cancel", ID: id, Pane: shell, Data: map[string]string{"uploadId": id}})
			continue
		}
		send(remote.Message{Type: "upload_chunk", ID: "chunk", Pane: shell, Data: map[string]any{"uploadId": id, "index": 0, "bytes": base64.StdEncoding.EncodeToString([]byte("x"))}})
		result := send(remote.Message{Type: "upload_finish", ID: id, Pane: shell, Data: map[string]string{"uploadId": id}})
		if string(mustReadPhoneFile(t, result.Data.(map[string]any)["path"].(string))) != "x" {
			t.Fatal(result)
		}
	}
	run := waitingRun(t, loopAwaiting)
	send(remote.Message{Type: "loop_detail", ID: "detail", Pane: run.ID})
	challenge := send(remote.Message{Type: "loop_prepare", ID: "prepare", Pane: run.ID, Data: map[string]string{"action": "reject"}}).Data.(map[string]any)
	send(remote.Message{Type: "loop_action", ID: "action", Pane: run.ID, Data: map[string]any{"action": "reject", "token": challenge["token"], "code": challenge["code"], "revision": challenge["revision"], "note": "revise"}})
	changed, err := loadLoopRun(run.ID)
	if err != nil || changed.State != loopRevising {
		t.Fatal(changed, err)
	}
	// Native transcript fixture, no model or engine process.
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "wire")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "wire.jsonl")
	appendTranscript(t, path, transcriptLine("user", "wire transcript"))
	pane := openTagged(t, Spec{Engine: "claude", Key: "wire", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "claude:wire")
	state, err := loadTranscriptState(path, "claude")
	if err != nil {
		t.Fatal(err)
	}
	send(remote.Message{Type: "transcript_cursor", ID: "transcript-cursor", Pane: pane, Data: map[string]string{"conversation": state.conversation}})
	page := send(remote.Message{Type: "transcript_page", ID: "page", Pane: pane, Data: map[string]any{"conversation": state.conversation, "before": 1}})
	if !strings.Contains(string(mustMarshalPhone(page.Data)), "wire transcript") {
		t.Fatal(page)
	}
	// Reopening an included saved conversation returns its pane; closing it removes the pane.
	saveLauncherCache([]aiSession{{ID: "wire", Tool: "claude"}})
	reopened := send(remote.Message{Type: "session_open", ID: "reopen", Data: map[string]string{"engine": "claude", "key": "wire"}})
	if reopened.Data.(map[string]any)["pane"] != pane {
		t.Fatal(reopened)
	}
	send(remote.Message{Type: "session_close", ID: "close-session", Pane: pane, Data: map[string]string{"key": "wire"}})
	if remotePaneExists(pane) {
		t.Fatal("session not closed")
	}
	// A shell the phone opens is included from creation, under its own id.
	chooseRemoteAccess(t, "terminal:new")
	created := send(remote.Message{Type: "shell_open", ID: "new-shell"}).Data.(map[string]any)["pane"].(string)
	if id := remotePaneID(created); !strings.HasPrefix(id, "terminal:") || remoteRequire(id, "test") != nil {
		t.Fatal("created shell not included", id)
	}
	// Closing a shell must actually remove the authorized pane.
	target := ""
	for _, row := range remoteSessionInventory() {
		if row["pane"] == shell {
			target = row["terminalTarget"]
		}
	}
	send(remote.Message{Type: "terminal_close", ID: "close-shell", Pane: shell, Target: target})
	if remotePaneExists(shell) {
		t.Fatal("terminal not closed")
	}
}

func mustReadPhoneFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// phoneWireSucceeded records each request type the channel answered ok.
var phoneWireSucceeded = map[string]bool{}

func mustMarshalPhone(data any) []byte { b, _ := json.Marshal(data); return b }

func phoneWireOK(t *testing.T, call func(...remote.Message) []remote.Message, m remote.Message) remote.Message {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	messages := call(m)
	for {
		for _, r := range messages {
			if r.ID != m.ID || r.Status == "pending" {
				continue
			}
			if r.Status == "ok" || r.Type == "term_input_ack" {
				phoneWireSucceeded[m.Type] = true
				return r
			}
			if r.Status == "refused" {
				t.Fatal(m.Type, r)
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("missing successful dispatch", m, messages)
		}
		time.Sleep(40 * time.Millisecond)
		messages = call()
	}
}
