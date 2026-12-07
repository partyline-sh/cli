package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/mailbox"
)

// phoneBoundaryMailbox collects two conversations through the collector (one working inside the
// repository that is about to become a boundary, one outside) and seals the first delivery, which
// is then in flight with its acknowledgement lost. The function it returns is run after the
// boundary is declared and checks everything that follows.
func phoneBoundaryMailbox(t *testing.T, inside, outside string) (after func()) {
	t.Helper()
	phones := []mailbox.Recipient{{Route: "phone", Mailbox: true, Enabled: true}}
	machine, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	phone, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	chooseRemoteAccess(t, "claude:in", "claude:out")
	dir := t.TempDir()
	source := func(name string) mailboxSource {
		return mailboxSource{Path: filepath.Join(dir, name+".jsonl"), Engine: "claude", ID: "claude:" + name}
	}
	// say appends one assistant line, as the engine writes it: its working folder is on the line.
	say := func(name, folder, id string) {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"uuid": id, "timestamp": time.Now().UTC().Format(time.RFC3339Nano), "cwd": folder, "type": "assistant", "message": map[string]any{"role": "assistant", "content": "text of " + id}})
		f, err := os.OpenFile(source(name).Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	collect := func() {
		t.Helper()
		o := newRemoteOutbox()
		defer o.Close()
		for _, name := range []string{"in", "out"} {
			if _, err := collectMailboxSource(o, source(name), phones, time.Now(), mailboxCollectBudget); err != nil {
				t.Fatal(err)
			}
		}
	}
	next := func() mailbox.Envelope {
		t.Helper()
		o := newRemoteOutbox()
		defer o.Close()
		e, err := o.Next("mac", "phone", machine, phone.Public)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// send seals what is left, as the sender does, and accepts each in order: a hole fails here.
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
	say("in", inside, "I1")
	say("in", inside, "I2")
	say("out", outside, "O1")
	collect()
	inFlight := next() // I1 is sealed and sent; its acknowledgement never arrives

	return func() {
		t.Helper()
		// The delivery in flight is retried with the bytes it was sealed with, then accepted; the
		// unsealed one from the boundary is gone, and the next conversation's entry takes its number.
		if again := next(); again.Sequence != inFlight.Sequence || !bytes.Equal(again.Ciphertext, inFlight.Ciphertext) {
			t.Fatal("the delivery in flight changed")
		}
		if got := send(); got != "I1 O1" {
			t.Fatalf("after the boundary the phone was sent %q, want the one in flight and the allowed one", got)
		}
		// The collector passes over what the session in the boundary says from now on.
		say("in", inside, "I3")
		say("out", outside, "O2")
		collect()
		if got := send(); got != "O2" {
			t.Fatalf("collected after the boundary: %q", got)
		}
		// A collector that decided before the boundary was declared queues afterwards: the
		// decision is made again when a delivery is sealed, so it is never sealed. One whose
		// origin is not known is treated the same way while a boundary is declared.
		late := mailbox.NewOutbox(relayDir())
		message := func(conversation, id, origin string) mailbox.Message {
			return mailbox.Message{V: 1, Conversation: conversation, ID: id, Rev: 1, At: "2026-12-06T00:00:00Z", Kind: "agent", Text: "text of " + id, Origin: origin}
		}
		if err := late.Queue([]mailbox.Message{message("claude:in", "I4", inside), message("claude:out", "O3", outside), message("claude:out", "U1", ""), message("claude:out", "O4", outside)}, phones, nil); err != nil {
			t.Fatal(err)
		}
		late.Close()
		if got := send(); got != "O3 O4" {
			t.Fatalf("queued behind the collector's back: %q", got)
		}
	}
}
