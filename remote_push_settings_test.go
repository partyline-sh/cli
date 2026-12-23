package main

import (
	"context"
	"net/http"
	"os"
	"partyline.sh/partyline/internal/remote"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPushCommandsCapabilityOptInAndAddress(t *testing.T) {
	_, p, _, o := mailboxSendFixture(t, 0)
	command := remote.Message{Type: "push_set", ID: "request", Data: map[string]string{"handle": "h", "secret": "s"}}
	for _, kind := range []string{"push_set", "push_info"} {
		command.Type = kind
		if r := remotePushCommand(p.ID, false, command); r.Status != "refused" {
			t.Fatal(r)
		}
	}
	command.Type = "push_set"
	if r := remotePushCommand(p.ID, true, command); r.Status != "ok" {
		t.Fatal(r)
	}
	if r := remotePushCommand(p.ID, true, remote.Message{Type: "push_info"}); r.Data.(map[string]string)["address"] != "" {
		t.Fatal(r)
	}
	for _, address := range []string{"http://push.test", "https://user:secret@push.test", "https://push.test/?token=x", "https://push.test/#fragment", "garbage"} {
		if validPushAddress(address) {
			t.Fatal(address)
		}
	}
	if !validPushAddress("https://push.test/send") {
		t.Fatal("valid address refused")
	}
	for _, data := range []any{map[string]string{"handle": "h"}, map[string]string{"handle": "h", "secret": "bad\nsecret"}, map[string]string{"handle": strings.Repeat("a", 513), "secret": "s"}} {
		if r := remotePushCommand(p.ID, true, remote.Message{Type: "push_set", Data: data}); r.Status != "refused" {
			t.Fatal(r)
		}
	}
	if r := remotePushCommand("unknown", true, command); r.Status != "refused" {
		t.Fatal(r)
	}
	if r := remotePushCommand(p.ID, true, remote.Message{Type: "push_set", Data: map[string]string{}}); r.Status != "ok" {
		t.Fatal(r)
	}
	phones, _ := remotePhones()
	if phones[0].PushSecret != "" || phones[0].PushHandle != "" {
		t.Fatal("registration retained")
	}
	if n, _ := o.AlertCount(p.ID, time.Now()); n != 0 {
		t.Fatal(n)
	}
	req, _ := http.NewRequest("POST", "https://elsewhere.test", nil)
	if pushHTTP.CheckRedirect(req, nil) != http.ErrUseLastResponse {
		t.Fatal("secret may follow redirect")
	}
}

func TestPushSettingValidatedAndPreserved(t *testing.T) {
	if err := (loopSettings{RemotePushAddress: "invalid"}).validate(); err != nil {
		t.Fatal("push address blocked loop validation", err)
	}
	mailboxSendFixture(t, 0)
	if err := writeSettings(loopSettings{RemotePushAddress: "http://push.test"}); err == nil {
		t.Fatal("insecure setting accepted")
	}
	address := "https://push.test/send"
	if err := writeSettings(loopSettings{RemotePushAddress: address}); err != nil {
		t.Fatal(err)
	}
	if err := saveSettings(loopSettings{AskMe: true}); err != nil {
		t.Fatal(err)
	}
	if err := withSettingsLock(func() error {
		s, err := loadSettings()
		if err != nil {
			return err
		}
		s.RemoteExcluded = []string{"chat"}
		return writeSettings(s)
	}); err != nil {
		t.Fatal(err)
	}
	settings, err := loadSettings()
	if err != nil || settings.RemotePushAddress != address {
		t.Fatal(settings, err)
	}
}

func TestPushLegacyWorkerDoesNotCreateState(t *testing.T) {
	_, p, _, o := mailboxSendFixture(t, 0)
	p.Mailbox = false
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	sendRemotePushRound(context.Background(), o, time.Now())
	for _, name := range []string{"phones.lock", "outbox.sqlite"} {
		if _, err := os.Stat(filepath.Join(relayDir(), name)); !os.IsNotExist(err) {
			t.Fatal("legacy worker touched state", name, err)
		}
	}
}
