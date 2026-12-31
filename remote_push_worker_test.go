package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func TestPushDisabledAndSlowServiceNeverBlocksDelivery(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 0)
	p.PushHandle, p.PushSecret = "h", "s"
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := mailbox.Message{V: 1, Conversation: "chat", Rev: 1, At: now.UTC().Format(time.RFC3339Nano), Kind: "chat", Text: "private", Alert: true}
	queue := func(id string) {
		t.Helper()
		m.ID = id
		if err := o.Queue([]mailbox.Message{m}, []mailbox.Recipient{{Route: p.ID, Mailbox: true, Enabled: true}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return mailboxResponse(200, `{"high":100}`) })
	old := pushHTTP
	t.Cleanup(func() { pushHTTP = old })
	pushHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("disabled push called HTTP")
		return mailboxResponse(200, `{}`)
	})}
	for i, configure := range []func(){
		func() {}, // unset address
		func() {
			p.DeliveryEnabled = false
			if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
				t.Fatal(err)
			}
		},
		func() {
			p.Mailbox = false
			p.DeliveryEnabled = true
			if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		p.Mailbox, p.DeliveryEnabled = true, true
		if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if err := writeSettings(loopSettings{RemotePushAddress: "https://push.test/send"}); err != nil {
				t.Fatal(err)
			}
		}
		queue(string(rune('a' + i)))
		// Accept the previously queued batch before changing settings; this tests
		// re-reading opt-in at push time rather than relying on the upload snapshot.
		if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
			t.Fatal(err)
		}
		configure()
		sendRemotePushRound(context.Background(), o, now)
	}
	p.Mailbox, p.DeliveryEnabled = true, true
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	if err := writeSettings(loopSettings{RemotePushAddress: "https://push.test/send"}); err != nil {
		t.Fatal(err)
	}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	pushHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		close(started)
		<-release
		return mailboxResponse(200, `{}`)
	})}
	queue("slow")
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	go func() { sendRemotePushRound(context.Background(), o, now); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("push not started")
	}
	queue("while-blocked")
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	if n, _ := o.Backlog(); n != 0 {
		t.Fatal("slow service blocked delivery", n)
	}
	// End the HTTP call before restoring package globals or closing the outbox.
	release <- struct{}{}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not finish")
	}
}
