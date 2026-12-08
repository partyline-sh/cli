package main

import (
	"bytes"
	"crypto/rand"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/mailbox"
	"partyline.sh/partyline/internal/relaycontract"
	"partyline.sh/partyline/internal/relayserver"
)

// Turning phone access off removes what is queued and not yet sealed, without a gap, and says
// what was in flight. The relay-facing cases are the shared ones, run here against the Go relay.
func TestRevokedQueuedDeliveriesAreRemovedWithoutAGap(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-mailbox-revoke-unused")
	phones := []mailbox.Recipient{{Route: "phone", Mailbox: true, Enabled: true}}
	machine, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	phone, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	message := func(id string) mailbox.Message { // "A1" is message 1 of conversation codex:A
		return mailbox.Message{V: 1, Conversation: "codex:" + id[:1], ID: id, Rev: 1, At: "2026-12-03T00:00:00Z", Kind: "agent", Text: "text of " + id}
	}
	collect := func(ids ...string) {
		t.Helper()
		var messages []mailbox.Message
		for _, id := range ids {
			messages = append(messages, message(id))
		}
		if err := remoteQueueMessages(messages, phones); err != nil {
			t.Fatal(err)
		}
	}
	// send seals, as the sender does, and returns what the phone would decrypt, accepting each.
	send := func() string {
		t.Helper()
		o := newRemoteOutbox()
		defer o.Close()
		batch, err := o.Batch("mac", "phone", machine, phone.Public)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range batch {
			messages, err := mailbox.Open(mailbox.Context{Machine: "mac", Route: "phone", Sequence: e.Sequence}, phone, machine.Public, e.Ciphertext)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, messages[0].ID)
			if err := o.Accept("phone", e.Sequence); err != nil {
				t.Fatal("the queue has a hole at", e.Sequence, err)
			}
		}
		return strings.Join(ids, " ")
	}
	off := func(id string) string {
		t.Helper()
		var out bytes.Buffer
		if err := remoteAccess([]string{"off", id}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	chooseRemoteAccess(t, "codex:A", "codex:B")

	// With every conversation included, the queue behaves as it always did.
	collect("A1", "B1")
	if r, err := remoteRevokeQueued(); err != nil || r != (mailbox.Revoked{}) || send() != "A1 B1" {
		t.Fatal(r, err)
	}

	collect("A2", "B2", "A3", "B3")
	said := off("codex:A")
	want := "Phone access off for codex:A.\nMailbox: 2 queued deliveries removed for good; turning access back on delivers only what is collected from then on. 0 already sealed for sending (in flight) will still arrive.\n"
	if said != want {
		t.Fatalf("%q", said)
	}
	if got := send(); got != "B2 B3" {
		t.Fatal(got)
	}

	// One delivery already sealed when access is turned off: it is in flight and still arrives.
	chooseRemoteAccess(t, "codex:A")
	collect("A4", "A5", "B4")
	o := newRemoteOutbox()
	sealed, err := o.Next("mac", "phone", machine, phone.Public)
	o.Close()
	if err != nil {
		t.Fatal(err)
	}
	if said := off("codex:A"); !strings.Contains(said, "Mailbox: 1 queued delivery removed for good") || !strings.Contains(said, " 1 already sealed for sending (in flight) will still arrive.") {
		t.Fatalf("%q", said)
	}
	o = newRemoteOutbox()
	again, err := o.Next("mac", "phone", machine, phone.Public)
	o.Close()
	if err != nil || !bytes.Equal(again.Ciphertext, sealed.Ciphertext) {
		t.Fatal("the delivery in flight changed", err)
	}
	if got := send(); got != "A4 B4" {
		t.Fatal(got)
	}

	// A collector that had read the list before access was turned off queues afterwards. The
	// decision is made again when a delivery is sealed, so the revoked one is never sealed.
	late := newRemoteOutbox()
	if err := late.Queue([]mailbox.Message{message("A6"), message("B5")}, phones, nil); err != nil {
		t.Fatal(err)
	}
	late.Close()
	if got := send(); got != "B5" {
		t.Fatal("a revoked delivery was sealed, or the allowed one was lost:", got)
	}

	// Turning access back on does not bring back what was removed; what is collected from then on is delivered.
	chooseRemoteAccess(t, "codex:A")
	collect("A3", "A5", "A6", "A7")
	if got := send(); got != "A7" {
		t.Fatal(got)
	}

	// An upgrade: deliveries queued by the version before, nothing chosen yet. The watcher's first
	// act removes everything not included.
	if err := updateRemoteInclusions(func([]string) []string { return nil }); err != nil {
		t.Fatal(err)
	}
	old := mailbox.NewOutbox(relayDir())
	if err := old.Queue([]mailbox.Message{message("C1"), message("B6")}, phones, nil); err != nil {
		t.Fatal(err)
	}
	old.Close()
	if r, err := remoteRevokeQueued(); err != nil || r.Removed != 2 || send() != "" {
		t.Fatal(r, err)
	}
	if said := off("chat"); said != "Phone access off for chat.\n" {
		t.Fatalf("with nothing to remove the command says nothing more: %q", said)
	}

	// The shared relay cases, against the Go relay.
	s, err := relayserver.Open(relayserver.Config{Database: filepath.Join(t.TempDir(), "private", "registry.sqlite"), Origin: "https://relay.test", InitialID: strings.Repeat("11", 16), InitialHash: relayserver.Digest(strings.Repeat("22", 32))})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s)
	t.Cleanup(func() { s.Close(); h.Close() })
	relaycontract.RunRevocation(t, relaycontract.Fixture{Origin: h.URL, Machine: strings.Repeat("11", 16), Token: strings.Repeat("22", 32)})
}
