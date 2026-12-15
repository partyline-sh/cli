package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func TestMailboxSettingChangeDuringTokenUpload(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 1)
	deliveryCommand(t, p.ID, "delivery_set", map[string]any{"on": true, "digest": strings.Repeat("12", 32)})
	relayHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/mailbox/token" {
			t.Fatal("uploaded after delivery disabled")
		}
		deliveryCommand(t, p.ID, "delivery_set", map[string]any{"on": false})
		return mailboxResponse(200, `{"ok":true}`)
	})
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	n, _ := o.Backlog()
	if n != 1 {
		t.Fatal(n)
	}
	phones, _ := remotePhones()
	if !phones[0].MailboxTokenPending || phones[0].DeliveryEnabled {
		t.Fatal("concurrent setting overwritten")
	}
}

func TestMailboxSendPhonesIndependent(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 1)
	other := p
	other.ID = strings.Repeat("23", 16)
	if err := saveDeliveryPhones([]remotePhone{p, other}); err != nil {
		t.Fatal(err)
	}
	if err := o.Queue([]mailbox.Message{{V: 1, Conversation: "chat", ID: "other", Rev: 1, At: "2026-12-03T00:00:00Z", Kind: "chat", Text: "secret"}},
		[]mailbox.Recipient{{Route: other.ID, Mailbox: true, Enabled: true}}, nil); err != nil {
		t.Fatal(err)
	}
	relayHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var b struct{ Phone string }
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Fatal(err)
		}
		if b.Phone == p.ID {
			return mailboxResponse(507, "full")
		}
		if b.Phone != other.ID {
			t.Fatal("wrong phone")
		}
		return mailboxResponse(200, `{"high":1}`)
	})
	if err := sendMailboxRound(context.Background(), c, "token", o); err == nil {
		t.Fatal("expected first phone refusal")
	}
	statuses, err := o.SendStatuses()
	if err != nil || len(statuses) != 2 {
		t.Fatal(statuses, err)
	}
	for _, s := range statuses {
		if s.Phone == p.ID && (s.Backlog != 1 || s.Error == "") {
			t.Fatal(s)
		}
		if s.Phone == other.ID && (s.Backlog != 0 || s.Error != "") {
			t.Fatal(s)
		}
	}
}

func TestMailboxWorkerCancellationAndIdleStatus(t *testing.T) {
	_, p, _, _ := mailboxSendFixture(t, 0)
	var out bytes.Buffer
	if err := printMailboxCollectStatus(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), p.ID+": backlog 0 parts") {
		t.Fatal(out.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { watchMailboxSend(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker ignored cancellation")
	}
}

func TestMailboxSendBackoffBounded(t *testing.T) {
	for _, attempt := range []int{0, 1, 3, 9, 1000} {
		ceiling := time.Second * time.Duration(1<<min(attempt, 9))
		if ceiling > 5*time.Minute {
			ceiling = 5 * time.Minute
		}
		for i := 0; i < 10; i++ {
			got := relayBackoff(attempt)
			if got < ceiling/2 || got > ceiling {
				t.Fatal(attempt, got)
			}
		}
	}
}

func TestMailboxSendRequiresCompleteAcceptance(t *testing.T) {
	c, _, _, o := mailboxSendFixture(t, 1)
	relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return mailboxResponse(200, `{}`)
	})
	if err := sendMailboxRound(context.Background(), c, "token", o); err == nil {
		t.Fatal("accepted missing high watermark")
	}
	n, _ := o.Backlog()
	if n != 1 {
		t.Fatal("discarded unaccepted row")
	}
}

func TestMailboxRemoteRelayStatus(t *testing.T) {
	_, _, _, _ = mailboxSendFixture(t, 1)
	called := false
	relayHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/status" {
			t.Fatal(r.URL.Path)
		}
		called = true
		return mailboxResponse(200, `{"connected":true}`)
	})
	remoteMain([]string{"relay", "status"})
	if !called {
		t.Fatal("remote relay status did not dispatch")
	}
}
