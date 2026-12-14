package main

import (
	"context"
	"crypto/rand"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/relayserver"
)

func TestMailboxEndToEnd(t *testing.T) {
	owner, token := strings.Repeat("ab", 16), strings.Repeat("cd", 32)
	r := &e2eRelay{t: t, config: relayserver.Config{Database: filepath.Join(e2eTemp(t), "relay.sqlite"), Origin: "https://relay.test", InitialID: owner, InitialHash: relayserver.Digest(token)}}
	r.restart()
	t.Cleanup(func() { r.server.Close() })
	oldHTTP := relayHTTP
	t.Cleanup(func() { relayHTTP = oldHTTP })
	relayHTTP = &http.Client{Transport: r}
	key, err := noise.DH25519.GenerateKeypair(rand.Reader)
	e2eOK(t, err)
	a := e2eNewMachine(t, r, key, owner, token)
	var invite struct{ Invite string }
	r.post("/invite", map[string]string{"id": owner, "token": token}, &invite, 200)
	var joined struct{ Token string }
	second := strings.Repeat("bc", 16)
	r.post("/join", map[string]string{"id": second, "invite": invite.Invite}, &joined, 200)
	b := e2eNewMachine(t, r, key, second, joined.Token)
	phone := &e2ePhone{path: filepath.Join(e2eTemp(t), "phone.sqlite")}
	phone.restart(t)
	t.Cleanup(func() { phone.db.Close() })

	for _, m := range []e2eMachine{a, b} {
		for n := uint64(1); n <= 12; n++ {
			m.collect(t, n)
		}
		r.fault = "drop"
		for i := 0; i < 3; i++ {
			if m.send(t) == nil {
				t.Fatal("injected upload failure hidden", i)
			}
			n, err := m.outbox.Backlog()
			e2eOK(t, err)
			if n != 12 {
				t.Fatal("failure discarded outbox", n)
			}
			e2eOK(t, m.outbox.Close()) // Reopen collector and uploader state from disk.
			r.restart()
			m.rescan(t)
		}
		e2eOK(t, m.send(t))
		e2eOK(t, m.send(t))
		batch := m.list(r, 0)
		if batch.Ack != 0 || batch.High != 12 {
			t.Fatal("wrong uploaded position")
		}
		// Phone interrupted after SQL writes: no cursor and no acknowledgement.
		if phone.save(t, m.c.MachineID, batch, true) {
			t.Fatal("failed phone write committed")
		}
		phone.restart(t)
		if phone.position(t, m.c.MachineID) != 0 || m.list(r, 0).Ack != 0 {
			t.Fatal("phone failure advanced position")
		}
		// Reordered responses are sorted; replay before ack must remain idempotent.
		for i, j := 0, len(batch.Envelopes)-1; i < j; i, j = i+1, j-1 {
			batch.Envelopes[i], batch.Envelopes[j] = batch.Envelopes[j], batch.Envelopes[i]
		}
		phone.save(t, m.c.MachineID, batch, false)
		phone.restart(t)
		phone.save(t, m.c.MachineID, batch, false)
		m.ack(r, 10) // Lose the response after relay commit, then restart both ends.
		r.restart()
		phone.restart(t)
		m.ack(r, 10)
		m.ack(r, 5)
		if got := m.list(r, 10); got.Ack != 10 {
			t.Fatal("stale ack moved position")
		}
		phone.save(t, m.c.MachineID, m.list(r, 10), false)
		m.ack(r, 12)
		phone.verify(t, m, key, 12)
		m.collect(t, 13)
		e2eOK(t, m.send(t))
	}
	t.Log("two machines: 12 numbered replies each saved once in source order after dropped, repeated and reordered requests and restarts")
	high := r.saturate(a)
	r.expire()
	// Use the real relay's minute retention sweep; no wall-clock delay is mocked.
	deadline := time.Now().Add(75 * time.Second)
	for {
		ba, bb := a.list(r, 12), b.list(r, 12)
		if len(ba.Envelopes) == 0 && len(bb.Envelopes) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("real retention sweep did not expire messages")
		}
		time.Sleep(time.Second)
	}
	r.restart()
	for i, m := range []e2eMachine{a, b} {
		end := uint64(13)
		if i == 0 {
			end = high
		}
		batch := m.list(r, 12)
		if len(batch.Tombstones) != 1 || batch.Tombstones[0] != (e2eGap{13, end}) {
			t.Fatal("lost prefix not shown")
		}
		phone.save(t, m.c.MachineID, batch, false)
		m.ack(r, end)
		phone.restart(t)
		phone.verify(t, m, key, end)
		// Revocation with an unsent row: local removal and relay deletion must survive restart.
		collectWrite(t, m.source.Path, collectRow("revoked-pending", time.Now().UTC().Format(time.RFC3339Nano), "pending at revocation"), true)
		m.rescan(t)
		t.Setenv("HOME", m.home)
		e2eOK(t, revokeRemotePhone(context.Background(), m.phone.ID))
		e2eOK(t, m.outbox.Close())
		r.restart()
		e2eOK(t, m.send(t))
		n, err := m.outbox.Backlog()
		e2eOK(t, err)
		if n != 0 {
			t.Fatal("revoked outbox survived")
		}
		for _, credential := range []string{m.device, m.mailboxToken} {
			for _, path := range []string{"/mailbox/list", "/mailbox/ack"} {
				r.post(path, map[string]any{"id": m.c.MachineID, "phone": m.phone.ID, "token": credential, "seq": end}, nil, 403)
			}
		}
		// Already saved ciphertext remains readable offline after computer revocation.
		phone.verify(t, m, key, end)
		e2ePrivate(t, m.home)
	}
	e2ePrivate(t, filepath.Dir(r.config.Database))
	e2ePrivate(t, filepath.Dir(phone.path))
	for _, dir := range []string{filepath.Dir(r.config.Database), filepath.Dir(phone.path)} {
		e2eOpaque(t, dir, []byte("private numbered reply"), key.Private, []byte(a.token), []byte(b.token), []byte(a.mailboxToken))
	}
	t.Log("reply 013 is a visible gap after capacity eviction/expiry; revocation deletes pending delivery; saved history remains readable")
}
