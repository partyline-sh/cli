package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
	"partyline.sh/partyline/internal/remote"
)

func TestPushAcceptanceMuteFailureAndPrivacy(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 0)
	s := loopSettings{RemotePushAddress: "https://push.test/send"}
	if err := writeSettings(s); err != nil {
		t.Fatal(err)
	}
	r := remotePushCommand(p.ID, true, remote.Message{Type: "push_set", Data: map[string]string{"handle": "opaque-handle", "secret": "send-secret-canary"}})
	if r.Status != "ok" {
		t.Fatal(r)
	}
	now := time.Now().UTC()
	m := mailbox.Message{V: 1, Conversation: "chat", ID: "1", Rev: 1, At: now.Format(time.RFC3339Nano), Kind: "chat", Text: "message-text-canary", Alert: true}
	queue := func(id string) {
		t.Helper()
		m.ID = id
		if err := o.Queue([]mailbox.Message{m}, []mailbox.Recipient{{Route: p.ID, Mailbox: true, Enabled: true}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	queue("1")
	old := pushHTTP
	t.Cleanup(func() { pushHTTP = old })
	calls := 0
	pushHTTP = &http.Client{CheckRedirect: old.CheckRedirect, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(r.Body)
		var payload map[string]string
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		if r.URL.String() != s.RemotePushAddress || r.Method != "POST" || len(payload) != 2 || payload["handle"] != "opaque-handle" || payload["secret"] != "send-secret-canary" || bytes.Contains(body, []byte(m.Text)) {
			t.Fatal("incorrect push request")
		}
		return nil, errors.New("send-secret-canary")
	})}
	sendRemotePushRound(context.Background(), o, now)
	if calls != 0 {
		t.Fatal("alert before acceptance")
	}
	relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return mailboxResponse(200, `{"high":100}`) })
	deliveryCommand(t, p.ID, "delivery_mute", map[string]any{"on": true, "conversation": "chat"})
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	sendRemotePushRound(context.Background(), o, now)
	if calls != 0 {
		t.Fatal("muted conversation alerted")
	}
	deliveryCommand(t, p.ID, "delivery_mute", map[string]any{"on": false, "conversation": "chat"})
	queue("2")
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	sendRemotePushRound(context.Background(), o, now)
	if calls != 1 {
		t.Fatal(calls)
	}
	if n, _ := o.Backlog(); n != 0 {
		t.Fatal("push failure retained messages", n)
	}
	o.Close() // restarts do not resend failed pushes
	sendRemotePushRound(context.Background(), o, now.Add(time.Second))
	queue("3")
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	sendRemotePushRound(context.Background(), o, now.Add(time.Second))
	if calls != 1 {
		t.Fatal("coalescing failed", calls)
	}
	var status bytes.Buffer
	if err := printMailboxCollectStatus(&status); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.String(), "alerts today (UTC, attempts): 1") || strings.Contains(status.String(), "canary") {
		t.Fatal(status.String())
	}
	phones, _ := remotePhones()
	if err := writePhones(phones, "seen", phones[0]); err != nil {
		t.Fatal(err)
	}
	if err := savePendingRemoteRevokes(phones); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"events.jsonl", "pending-revokes.json"} {
		b, err := os.ReadFile(filepath.Join(relayDir(), file))
		if err != nil || bytes.Contains(b, []byte("send-secret-canary")) {
			t.Fatal(file, err)
		}
	}
	if err := revokeRemotePhone(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	if err := filepath.Walk(relayDir(), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		want := os.FileMode(0600)
		if info.IsDir() {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode %o", path, info.Mode().Perm())
		}
		if !info.IsDir() {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			if bytes.Contains(b, []byte("send-secret-canary")) {
				t.Errorf("secret survived removal in %s", path)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
