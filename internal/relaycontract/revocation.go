package relaycontract

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/mailbox"
)

// RevocationCases is how many revocation cases Run must complete against a relay. A case that
// is skipped or cut short is not counted, and Run fails when the count differs.
const RevocationCases = 5

// queue is a computer's outbox and its phone, talking to the relay under test: deliveries are
// queued and sealed by the real outbox, put with the computer's token, and read back and
// decrypted with the phone's token and key.
type queue struct {
	c            client
	phone, token string
	o            *mailbox.Outbox
	dir          string
	machine, key noise.DHKey
	// everything is the state before access was chosen per session; then only included counts.
	everything bool
	included   map[string]bool
}

func newQueue(t *testing.T, f Fixture) *queue {
	t.Helper()
	q := &queue{c: client{t, f}, phone: randomID(), dir: t.TempDir(), everything: true, included: map[string]bool{}}
	q.token = q.c.token(f.Machine, f.Token, q.phone)
	var err error
	if q.machine, err = noise.DH25519.GenerateKeypair(rand.Reader); err != nil {
		t.Fatal(err)
	}
	if q.key, err = noise.DH25519.GenerateKeypair(rand.Reader); err != nil {
		t.Fatal(err)
	}
	q.open()
	return q
}

// open is also a restart: a new outbox over the same files.
func (q *queue) open() {
	if q.o != nil {
		q.o.Close()
	}
	q.o = mailbox.NewOutbox(q.dir)
	q.o.Included = func(conversation, _ string) (bool, error) { return q.everything || q.included[conversation], nil }
	q.c.t.Cleanup(func() { q.o.Close() })
}

func (q *queue) add(ids ...string) {
	q.c.t.Helper()
	var messages []mailbox.Message
	for _, id := range ids { // "A1" is message 1 of conversation codex:A
		messages = append(messages, mailbox.Message{V: 1, Conversation: "codex:" + id[:1], ID: id, Rev: 1, At: "2026-12-03T00:00:00Z", Kind: "agent", Text: "text of " + id})
	}
	if err := q.o.Queue(messages, []mailbox.Recipient{{Route: q.phone, Mailbox: true, Enabled: true}}, nil); err != nil {
		q.c.t.Fatal(err)
	}
}

// allow is the list after the person has chosen: only these conversations are included.
func (q *queue) allow(conversations ...string) mailbox.Revoked {
	q.c.t.Helper()
	q.everything, q.included = false, map[string]bool{}
	for _, c := range conversations {
		q.included["codex:"+c] = true
	}
	r, err := q.o.Revoke()
	if err != nil {
		q.c.t.Fatal(err)
	}
	return r
}

// sealFirst seals only the oldest delivery, as a sender does just before it is interrupted.
func (q *queue) sealFirst() []mailbox.Envelope {
	q.c.t.Helper()
	e, err := q.o.Next(q.c.f.Machine, q.phone, q.machine, q.key.Public)
	if err != nil {
		q.c.t.Fatal(err)
	}
	return []mailbox.Envelope{e}
}

// seal is the sender's batch: everything sealed before, then everything that may be sealed now.
func (q *queue) seal() []mailbox.Envelope {
	q.c.t.Helper()
	batch, err := q.o.Batch(q.c.f.Machine, q.phone, q.machine, q.key.Public)
	if err != nil {
		q.c.t.Fatal(err)
	}
	return batch
}

func (q *queue) mailbox(path string, body map[string]any) (int, map[string]json.RawMessage) {
	q.c.t.Helper()
	raw, _ := json.Marshal(body)
	request, _ := http.NewRequest("POST", q.c.f.Origin+path, bytes.NewReader(raw))
	request.Header.Set("Content-Type", "application/json")
	// The mailbox is refused over plain HTTP. The fixtures serve HTTP on loopback, where a TLS
	// front end is trusted to say which scheme the request arrived on.
	request.Header.Set("X-Forwarded-Proto", "https")
	r, err := q.c.f.HTTP.Do(request)
	if err != nil {
		q.c.t.Fatal(err)
	}
	defer r.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var out map[string]json.RawMessage
	_ = json.Unmarshal(data, &out)
	return r.StatusCode, out
}

// put sends sealed envelopes; with acknowledged false the reply is "lost": the relay has them
// and the outbox does not know.
func (q *queue) put(batch []mailbox.Envelope, acknowledged bool) {
	q.c.t.Helper()
	type envelope struct {
		Seq  uint64 `json:"seq"`
		Data []byte `json:"data"`
	}
	var rows []envelope
	for _, e := range batch {
		rows = append(rows, envelope{e.Sequence, e.Ciphertext})
	}
	status, out := q.mailbox("/mailbox/put", map[string]any{"id": q.c.f.Machine, "token": q.c.f.Token, "phone": q.phone, "envelopes": rows})
	var high uint64
	_ = json.Unmarshal(out["high"], &high)
	if status != 200 || high != batch[len(batch)-1].Sequence {
		q.c.t.Fatalf("the relay refused the deliveries: HTTP %d, high %d, sent through %d", status, high, batch[len(batch)-1].Sequence)
	}
	if !acknowledged {
		return
	}
	for _, e := range batch {
		if err := q.o.Accept(q.phone, e.Sequence); err != nil {
			q.c.t.Fatal(err)
		}
	}
}

// stream is what the phone reads and decrypts, in order, with each envelope's bytes.
func (q *queue) stream() (ids []string, bytesAt map[uint64][]byte) {
	q.c.t.Helper()
	bytesAt = map[uint64][]byte{}
	var after uint64
	for {
		status, out := q.mailbox("/mailbox/list", map[string]any{"id": q.c.f.Machine, "token": q.token, "phone": q.phone, "after": after})
		var envelopes []struct {
			Seq  uint64 `json:"seq"`
			Data []byte `json:"data"`
		}
		if status != 200 || json.Unmarshal(out["envelopes"], &envelopes) != nil {
			q.c.t.Fatalf("mailbox list: HTTP %d", status)
		}
		if len(envelopes) == 0 {
			return ids, bytesAt
		}
		for _, e := range envelopes {
			if e.Seq != after+1 {
				q.c.t.Fatalf("the phone's stream has a hole: %d after %d", e.Seq, after)
			}
			messages, err := mailbox.Open(mailbox.Context{Machine: q.c.f.Machine, Route: q.phone, Sequence: e.Seq}, q.key, q.machine.Public, e.Data)
			if err != nil {
				q.c.t.Fatal(err)
			}
			for _, m := range messages {
				if m.Text != "text of "+m.ID || m.Conversation != "codex:"+m.ID[:1] {
					q.c.t.Fatal("unexpected message", m)
				}
				ids = append(ids, m.ID)
			}
			bytesAt[e.Seq], after = e.Data, e.Seq
		}
	}
}

func (q *queue) expect(want string) {
	q.c.t.Helper()
	ids, _ := q.stream()
	if got := strings.Join(ids, " "); got != want {
		q.c.t.Fatalf("the phone read %q, want %q", got, want)
	}
}

// revocation runs the cases and returns how many completed.
func revocation(t *testing.T, f Fixture) (ran int) {
	run := func(name string, body func(t *testing.T, q *queue)) {
		t.Run(name, func(t *testing.T) {
			body(t, newQueue(t, f))
			ran++
		})
	}
	run("a: nothing sealed, one conversation turned off", func(t *testing.T, q *queue) {
		q.add("A1", "B1", "A2", "B2")
		if r := q.allow("B"); r.Removed != 2 || r.InFlight != 0 {
			t.Fatal(r)
		}
		batch := q.seal()
		if len(batch) != 2 || batch[0].Sequence != 1 || batch[1].Sequence != 2 {
			t.Fatal("B's deliveries are not numbered without a hole", batch)
		}
		q.put(batch, true)
		q.expect("B1 B2") // nothing of A: no message, no text, no conversation id
	})
	inFlight := func(name string, sent bool) {
		run(name, func(t *testing.T, q *queue) {
			q.add("A1", "B1", "A2", "B2")
			sealed := q.sealFirst()
			if sent {
				q.put(sealed, false) // the relay has A1; its acknowledgement never arrived
			}
			if r := q.allow("B"); r.Removed != 1 || r.InFlight != 1 {
				t.Fatal(r)
			}
			batch := q.seal()
			if len(batch) != 3 || batch[0].Sequence != 1 || batch[2].Sequence != 3 || !bytes.Equal(batch[0].Ciphertext, sealed[0].Ciphertext) {
				t.Fatal("A1 was not retried with its sealed bytes, or the queue has a hole")
			}
			q.put(batch, true)
			ids, at := q.stream()
			if strings.Join(ids, " ") != "A1 B1 B2" || !bytes.Equal(at[1], sealed[0].Ciphertext) {
				t.Fatal(ids)
			}
		})
	}
	inFlight("b: sealed and put, acknowledgement lost, then turned off", true)
	inFlight("c: sealed, put not committed, then turned off", false)
	run("d: restart after sealing and before the first request", func(t *testing.T, q *queue) {
		q.add("A1", "A2")
		sealed := q.sealFirst()
		q.open() // the process restarts with A1 sealed and nothing sent
		if r := q.allow(); r.Removed != 1 || r.InFlight != 1 {
			t.Fatal(r)
		}
		batch := q.seal()
		if len(batch) != 1 || !bytes.Equal(batch[0].Ciphertext, sealed[0].Ciphertext) {
			t.Fatal("the sealed delivery was not kept as it was")
		}
		q.put(batch, true)
		q.expect("A1")
	})
	run("e: upgrade with deliveries sealed and unsealed", func(t *testing.T, q *queue) {
		q.add("A1", "B1", "C1", "B2") // queued by the version before access was chosen per session
		sealed := q.sealFirst()
		q.open() // the upgraded version starts; only B has been turned on
		if r := q.allow("B"); r.Removed != 1 || r.InFlight != 1 {
			t.Fatal(r)
		}
		batch := q.seal()
		if len(batch) != 3 || batch[2].Sequence != 3 || !bytes.Equal(batch[0].Ciphertext, sealed[0].Ciphertext) {
			t.Fatal(batch)
		}
		q.put(batch, true)
		q.expect("A1 B1 B2") // C, with nothing sealed, is absent altogether
	})
	return ran
}
