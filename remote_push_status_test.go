package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func TestPushResultStatusSanitizedAndRemoved(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 0)
	p.PushHandle, p.PushSecret = "handle", "secret-canary"
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	if err := writeSettings(loopSettings{RemotePushAddress: "https://push.test/send"}); err != nil {
		t.Fatal(err)
	}
	old := pushHTTP
	t.Cleanup(func() { pushHTTP = old })
	relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return mailboxResponse(200, `{"high":100}`)
	})
	now := time.Now().UTC()
	for i, code := range []int{401, 503, 0, 204} {
		at := now.Add(time.Duration(i) * 2 * time.Minute)
		m := mailbox.Message{V: 1, Conversation: "chat", ID: fmt.Sprint(i), Rev: 1, At: at.Format(time.RFC3339Nano), Kind: "chat", Text: "text-canary", Alert: true}
		if err := o.Queue([]mailbox.Message{m}, []mailbox.Recipient{{Route: p.ID, Mailbox: true, Enabled: true}}, nil); err != nil {
			t.Fatal(err)
		}
		if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
			t.Fatal(err)
		}
		pushHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			if code == 0 {
				return nil, errors.New("https://secret-canary@push.test/text-canary")
			}
			return mailboxResponse(code, "secret-canary text-canary")
		})}
		sendRemotePushRound(context.Background(), o, at)
		o.Close()
		var out bytes.Buffer
		if err := printMailboxCollectStatus(&out); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("last push: HTTP %d", code)
		if code == 0 {
			want = "last push: transport error"
		}
		if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "canary") || strings.Contains(out.String(), "push.test") {
			t.Fatal(out.String())
		}
	}
	if err := o.RemovePhone(p.ID); err != nil {
		t.Fatal(err)
	}
	// A late HTTP result cannot recreate a removed phone's diagnostic state.
	if err := o.PushResult(p.ID, 401); err != nil {
		t.Fatal(err)
	}
	if status, err := o.PushStatus(p.ID); err != nil || status != "" {
		t.Fatal(status, err)
	}
}
