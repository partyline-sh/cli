package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"partyline.sh/partyline/internal/mailbox"
)

func TestRemoteExclusionCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	original := loopSettings{Builder: []string{"codex:test-model"}, AskMe: true}
	if err := saveSettings(original); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for _, args := range [][]string{{"include", "codex:session"}, {"include", "chat"}, {"exclude", "codex:session"}, {"excluded"}} {
		if err := remoteExclusion(args, &out); err != nil {
			t.Fatal(err)
		}
	}
	// include only lifts a mailbox exclusion: it turns nothing on for the phone.
	want := "Old mailbox exclusion removed for codex:session. The mailbox now collects only for sessions with phone access: turn it on with ptln remote access on codex:session\n" +
		"Old mailbox exclusion removed for chat. The mailbox now collects only for sessions with phone access: turn it on with ptln remote access on chat\n" +
		"Phone access off for codex:session.\n" +
		"off\tswitch\t-\t-\t-\tchat\noff\tswitch\t-\t-\t-\tjobs\noff\tswitch\t-\t-\t-\tloops\n" +
		"off\tshell creation (whole account, every paired phone)\t-\t-\t-\tphone:new\noff\tshell creation (whole account, every paired phone)\t-\t-\t-\tterminal:new\n"
	if out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
	s, err := loadSettings()
	if err != nil || !s.AskMe || !reflect.DeepEqual(s.Builder, original.Builder) || len(s.RemoteIncluded) != 0 || len(s.RemoteExcluded) != 0 {
		t.Fatal(s, err)
	}
	for _, path := range []string{stateDir(), settingsPath()} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		want := os.FileMode(0600)
		if info.IsDir() {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Fatal(path, info.Mode())
		}
	}
}
func TestRemoteExclusionValidationAndDisabledDelivery(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := remoteQueueMessages(nil, []mailbox.Recipient{{Route: "old", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".partyline")); !os.IsNotExist(err) {
		t.Fatal("disabled delivery created state", err)
	}
	for _, args := range [][]string{{"exclude"}, {"include"}, {"excluded", "extra"}, {"exclude", "%1"}, {"exclude", "codex:"}, {"exclude", "codex:x\ntext"}} {
		if err := remoteExclusion(args, io.Discard); err == nil {
			t.Fatal("accepted", args)
		}
	}
}
func TestRemoteExclusionsSurviveStaleSettingsSave(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stale, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	chooseRemoteAccess(t, "chat")
	stale.AskMe = true
	if err := saveSettings(stale); err != nil {
		t.Fatal(err)
	}
	s, err := loadSettings()
	if err != nil || !s.AskMe || !reflect.DeepEqual(s.RemoteIncluded, []string{"chat"}) {
		t.Fatal("stale save removed inclusions", s, err)
	}
}

// The mailbox queues only for conversations with phone access. The old exclusion list and the
// include alias decide nothing any more.
func TestMailboxQueuesOnlyIncludedConversations(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	message := mailbox.Message{V: 1, Conversation: "codex:session", ID: "one", Rev: 1, At: "2026-12-03T00:00:00Z", Kind: "agent", Text: "private"}
	phones := []mailbox.Recipient{{Route: "phone", Enabled: true, Mailbox: true}}
	queued := func() bool {
		if err := remoteQueueMessages([]mailbox.Message{message}, phones); err != nil {
			t.Fatal(err)
		}
		o := mailbox.NewOutbox(relayDir())
		defer o.Close()
		backlog, err := o.Backlog()
		return err == nil && backlog > 0
	}
	if queued() {
		t.Fatal("a conversation that was never chosen was queued")
	}
	if err := remoteExclusion([]string{"include", message.Conversation}, io.Discard); err != nil || queued() {
		t.Fatal("the include alias queued for the mailbox", err)
	}
	chooseRemoteAccess(t, message.Conversation)
	if !queued() {
		t.Fatal("an included conversation was not queued")
	}
}
