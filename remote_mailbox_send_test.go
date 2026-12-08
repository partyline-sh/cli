package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/mailbox"
)

func mailboxSendFixture(t *testing.T, count int) (relayConfig, remotePhone, noise.DHKey, *mailbox.Outbox) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	c, err := newRelayConfig("https://relay.test", strings.Repeat("ab", 16))
	if err != nil {
		t.Fatal(err)
	}
	if err = saveRelay(c, strings.Repeat("cd", 32)); err != nil {
		t.Fatal(err)
	}
	phone, err := noise.DH25519.GenerateKeypair(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p := remotePhone{ID: strings.Repeat("ef", 16), Static: phone.Public, Mailbox: true, DeliveryEnabled: true}
	if err = saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	o := mailbox.NewOutbox(relayDir())
	t.Cleanup(func() { o.Close() })
	var messages []mailbox.Message
	for i := 0; i < count; i++ {
		messages = append(messages, mailbox.Message{V: 1, Conversation: "chat", ID: fmt.Sprint(i), Rev: 1, At: "2026-12-03T00:00:00Z", Kind: "chat", Text: "secret message text"})
	}
	if err = o.Queue(messages, []mailbox.Recipient{{Route: p.ID, Mailbox: true, Enabled: true}}, nil); err != nil {
		t.Fatal(err)
	}
	old := relayHTTP
	t.Cleanup(func() { relayHTTP = old })
	// Any test must explicitly replace this transport to permit a request.
	relayHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected HTTP request")
		return nil, errors.New("unexpected request")
	})}
	return c, p, phone, o
}

func mailboxResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

func TestMailboxSendLostResponseRestartAndRefusal(t *testing.T) {
	c, p, phone, o := mailboxSendFixture(t, 12)
	var first []byte
	requests := 0
	relayHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		raw, _ := io.ReadAll(r.Body)
		if bytes.Contains(raw, []byte("secret message text")) {
			t.Fatal("plaintext uploaded")
		}
		var b struct {
			ID, Token, Phone string
			Envelopes        []struct {
				Seq  uint64
				Data []byte
			}
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/mailbox/put" || b.ID != c.MachineID || b.Phone != p.ID || b.Token != strings.Repeat("cd", 32) {
			t.Fatal("wrong routing/auth")
		}
		if requests <= 3 {
			if len(b.Envelopes) != 10 {
				t.Fatal("not batched")
			}
			if requests == 1 {
				first = raw
			} else if !bytes.Equal(raw, first) {
				t.Fatal("retry changed bytes")
			}
			machine, _ := pairStatic()
			for i, e := range b.Envelopes {
				if e.Seq != uint64(i+1) {
					t.Fatal("sequence skipped")
				}
				m, err := mailbox.Open(mailbox.Context{Machine: c.MachineID, Route: p.ID, Sequence: e.Seq}, phone, machine.Public, e.Data)
				if err != nil || len(m) != 1 || m[0].ID != fmt.Sprint(i) {
					t.Fatalf("decrypt: %v %v", m, err)
				}
			}
		}
		switch requests {
		case 1:
			return nil, errors.New("lost response with secret token")
		case 2:
			return mailboxResponse(507, "secret refusal text")
		case 3:
			return mailboxResponse(200, `{"high":10}`)
		default:
			if len(b.Envelopes) != 2 || b.Envelopes[0].Seq != 11 {
				t.Fatal("wrong remaining batch")
			}
			return mailboxResponse(200, `{"high":12}`)
		}
	})
	for i := 0; i < 2; i++ {
		if err := sendMailboxRound(context.Background(), c, strings.Repeat("cd", 32), o); err == nil {
			t.Fatal("expected failed upload")
		}
		n, _ := o.Backlog()
		if n != 12 {
			t.Fatal("refusal discarded rows")
		}
		if err := o.Close(); err != nil {
			t.Fatal(err)
		} // reopen durable ciphertext
	}
	var status bytes.Buffer
	if err := printMailboxCollectStatus(&status); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.String(), "backlog 12 parts; last error: upload needs retry") || strings.Contains(status.String(), "secret") {
		t.Fatal(status.String())
	}
	for i := 0; i < 2; i++ {
		if err := sendMailboxRound(context.Background(), c, strings.Repeat("cd", 32), o); err != nil {
			t.Fatal(err)
		}
	}
	n, _ := o.Backlog()
	if n != 0 {
		t.Fatal(n)
	}
	statuses, err := o.SendStatuses()
	if err != nil || len(statuses) != 1 || statuses[0].Error != "" {
		t.Fatal(statuses, err)
	}
	if err = filepath.Walk(relayDir(), func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		want := os.FileMode(0600)
		if info.IsDir() {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s: %o", path, info.Mode().Perm())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMailboxSendOldAndDisabledPhones(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 1)
	p.Mailbox = false
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	p.Mailbox, p.DeliveryEnabled = true, false
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	n, _ := o.Backlog()
	if n != 1 {
		t.Fatal(n)
	}
}
