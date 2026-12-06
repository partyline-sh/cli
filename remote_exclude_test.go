package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"partyline.sh/partyline/internal/mailbox"
)

func TestRemoteExclusionCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	original := loopSettings{Builder: []string{"claude:haiku"}, AskMe: true}
	if err := saveSettings(original); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	for _, args := range [][]string{{"exclude", "codex:session"}, {"exclude", "chat"}, {"exclude", "codex:session"}, {"excluded"}} {
		if err := remoteExclusion(args, &out); err != nil {
			t.Fatal(err)
		}
	}
	if out.String() != "chat\ncodex:session\n" {
		t.Fatal(out.String())
	}
	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Builder, original.Builder) || !s.AskMe {
		t.Fatal("lost unrelated settings")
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
	phones := []mailbox.Recipient{{Route: "phone", Mailbox: true, Enabled: true}}
	m := mailbox.Message{V: 1, Conversation: "codex:session", ID: "one", Rev: 1, At: "now", Kind: "agent", Text: "private"}
	if err = remoteQueueMessages([]mailbox.Message{m}, phones); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(relayDir(), "outbox.sqlite")); !os.IsNotExist(err) {
		t.Fatal("excluded session stored", err)
	}
	if err = remoteExclusion([]string{"include", "codex:session"}, &out); err != nil {
		t.Fatal(err)
	}
	if err = remoteQueueMessages([]mailbox.Message{m}, phones); err != nil {
		t.Fatal(err)
	}
	o := mailbox.NewOutbox(relayDir())
	defer o.Close()
	n, err := o.Backlog()
	if err != nil || n != 1 {
		t.Fatal(n, err)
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
	var out bytes.Buffer
	for _, args := range [][]string{{"exclude"}, {"include"}, {"excluded", "extra"}, {"exclude", "%1"}, {"exclude", "codex:"}, {"exclude", "codex:x\ntext"}} {
		if err := remoteExclusion(args, &out); err == nil {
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
	var out bytes.Buffer
	if err = remoteExclusion([]string{"exclude", "chat"}, &out); err != nil {
		t.Fatal(err)
	}
	stale.AskMe = true
	if err = saveSettings(stale); err != nil {
		t.Fatal(err)
	}
	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !s.AskMe || !reflect.DeepEqual(s.RemoteExcluded, []string{"chat"}) {
		t.Fatal("stale save removed exclusions")
	}
}
