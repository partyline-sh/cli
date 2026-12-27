package main

import (
	"strings"
	"testing"
)

// The folder a chat message is recorded from is its session's, not the posting command's: a
// session that runs `cd /tmp && ptln chat send` is recorded in its own folder. Once that folder
// is in a boundary the session cannot send from anywhere, and what it sent earlier, whatever
// folder that recorded, is withheld from other sessions, history and the phone.
func TestChatOriginIsTheSendingSessionsFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-boundary-chat-sender-unused")
	inside, outside := resolveDir(t.TempDir()), resolveDir(t.TempDir())
	prevFolders, prevPane := chatSessionFolders, chatAncestorPane
	t.Cleanup(func() { chatSessionFolders, chatAncestorPane = prevFolders, prevPane })
	chatSessionFolders = func() map[string]string { return map[string]string{"k-in": inside} }
	chatAncestorPane = func() string { return "" }
	t.Setenv("TMUX_PANE", "")
	t.Setenv("CODEX_THREAD_ID", "")
	if err := withChatLock(func(r *chatRoom) error {
		r.Members = []chatMember{{Key: "k-in", Name: "#1 claude", Engine: "claude"}, {Key: "k-out", Name: "#2 claude", Engine: "claude"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Chdir(outside)
	t.Setenv("PARTYLINE_SESSION_KEY", "k-in")
	if err := chatSendFrom([]string{"k-in"}, "posted from another folder"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PARTYLINE_SESSION_KEY", "k-out") // no record: its own folder is the fallback
	if err := chatSendFrom([]string{"k-out"}, "posted with no record"); err != nil {
		t.Fatal(err)
	}
	post(t, chatMessage{From: "k-in", Name: "#1 claude", Text: "recorded in the wrong folder by an older partyline", Dir: outside})
	dirs := map[string]string{}
	for _, m := range readChat() {
		dirs[m.Text] = m.Dir
	}
	if dirs["posted from another folder"] != inside || dirs["posted with no record"] != outside {
		t.Fatalf("recorded folders: %q", dirs)
	}

	declareBoundaries(t, open(inside))
	t.Setenv("PARTYLINE_SESSION_KEY", "k-in")
	if err := chatSendFrom([]string{"k-in"}, "after the boundary"); err == nil || !strings.Contains(err.Error(), inside+" is in the boundary") {
		t.Fatalf("a boundary session sent from %s: %v", outside, err)
	}
	var others []string
	for _, m := range chatForOthers(readChat()) {
		others = append(others, m.Text)
	}
	if got := strings.Join(others, "|"); got != "posted with no record" {
		t.Fatalf("other sessions are handed %q", got)
	}
	for _, m := range readChat() {
		if m.From == "k-in" && chatOrigin(m) != inside {
			t.Errorf("the phone's origin for %q is %q, not the session's folder", m.Text, chatOrigin(m))
		}
	}
}
