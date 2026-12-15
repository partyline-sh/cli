package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/remote"
)

func deliveryCommand(t *testing.T, route, kind string, data any) {
	t.Helper()
	r := remoteDeliveryCommand(route, true, remote.Message{Type: kind, Data: data})
	if r.Status != "ok" {
		t.Fatal(r)
	}
}

func TestMailboxDeliverySettingsAndTokenRetry(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 1)
	cmd := remote.Message{Type: "delivery_set", Data: map[string]any{"on": true, "digest": strings.Repeat("12", 32)}}
	if r := remoteDeliveryCommand(p.ID, false, cmd); r.Status != "refused" {
		t.Fatal(r)
	}
	before, _ := remotePhones()
	if before[0].MailboxTokenPending {
		t.Fatal("old peer changed state")
	}
	if r := remoteDeliveryCommand(p.ID, true, remote.Message{Type: "delivery_set", Data: map[string]any{"on": true, "digest": "raw secret"}}); r.Status != "refused" {
		t.Fatal(r)
	}
	deliveryCommand(t, p.ID, "delivery_set", cmd.Data)
	deliveryCommand(t, p.ID, "delivery_mute", map[string]any{"on": true, "conversation": "chat"})
	phones, _ := remotePhones()
	if !phones[0].DeliveryMuted["chat"] || !phones[0].MailboxTokenPending {
		t.Fatal(phones)
	}
	attempts := 0
	relayHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path == "/mailbox/token" {
			attempts++
			want := strings.Repeat("12", 32)
			if attempts == 3 {
				want = ""
			}
			if body["digest"] != want {
				t.Fatal("wrong digest", body)
			}
			if attempts == 1 {
				return nil, errors.New("offline")
			}
			return mailboxResponse(200, `{"ok":true}`)
		}
		if attempts != 2 {
			t.Fatal("uploaded before token registration")
		}
		return mailboxResponse(200, `{"high":1}`)
	})
	if err := sendMailboxRound(context.Background(), c, "token", o); err == nil {
		t.Fatal("expected token failure")
	}
	phones, _ = remotePhones()
	if !phones[0].MailboxTokenPending {
		t.Fatal("lost token retry")
	}
	o.Close()
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	phones, _ = remotePhones()
	if phones[0].MailboxTokenPending {
		t.Fatal("registration still pending")
	}
	n, _ := o.Backlog()
	if n != 0 {
		t.Fatal("mute stopped delivery")
	}
	deliveryCommand(t, p.ID, "delivery_set", map[string]any{"on": false})
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	phones, _ = remotePhones()
	if phones[0].MailboxDigest != "" || phones[0].DeliveryEnabled {
		t.Fatal(phones)
	}
	deliveryCommand(t, p.ID, "delivery_mute", map[string]any{"on": false, "conversation": "chat"})
	phones, _ = remotePhones()
	if phones[0].DeliveryMuted["chat"] {
		t.Fatal("unmute failed")
	}
}

func TestMailboxRevokeRetriesAndDeletesOutbox(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 2)
	calls := 0
	relayHTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/device-revoke" {
			t.Fatal(r.URL.Path)
		}
		calls++
		if calls == 1 {
			return nil, errors.New("offline")
		}
		if calls == 2 {
			return mailboxResponse(403, "refused")
		}
		return mailboxResponse(200, `{"ok":true}`)
	})
	if err := revokeRemotePhone(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	n, _ := o.Backlog()
	if n != 0 {
		t.Fatal("revoked rows retained")
	}
	phones, _ := remotePhones()
	if len(phones) != 0 {
		t.Fatal("phone retained")
	}
	pending, _ := pendingRemoteRevokes()
	if len(pending) != 1 {
		t.Fatal("retry intent lost")
	}
	o.Close()
	if err := sendMailboxRound(context.Background(), c, "token", o); err == nil {
		t.Fatal("expected offline")
	}
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	pending, _ = pendingRemoteRevokes()
	if len(pending) != 0 || calls != 3 {
		t.Fatal(pending, calls)
	}
	statuses, err := o.SendStatuses()
	if err != nil || len(statuses) != 0 {
		t.Fatal(statuses, err)
	}
}
