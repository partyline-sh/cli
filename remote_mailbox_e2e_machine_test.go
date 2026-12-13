package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/mailbox"
)

type e2eMachine struct {
	home, token, device, mailboxToken string
	c                                 relayConfig
	phone                             remotePhone
	public                            []byte
	source                            mailboxSource
	outbox                            *mailbox.Outbox
}

func e2eNumber(n uint64) string { return fmt.Sprintf("%03d", n) }
func e2eNewMachine(t *testing.T, r *e2eRelay, key noise.DHKey, id, token string) e2eMachine {
	t.Helper()
	m := e2eMachine{home: e2eTemp(t), token: token, mailboxToken: strings.Repeat("67", 32)}
	t.Setenv("HOME", m.home)
	var err error
	m.c, err = newRelayConfig("https://relay.test", id)
	e2eOK(t, err)
	e2eOK(t, saveRelay(m.c, token))
	m.phone = remotePhone{ID: strings.Repeat("ef", 16), Static: key.Public, Mailbox: true, DeliveryEnabled: true, MailboxDigest: mailboxDigest([]byte(m.mailboxToken)), MailboxTokenPending: true}
	var out struct{ Token string }
	r.post("/device-token", map[string]any{"id": id, "token": token, "phone": m.phone.ID}, &out, 200)
	m.device = out.Token
	e2eOK(t, saveDeliveryPhones([]remotePhone{m.phone}))
	static, err := pairStatic()
	e2eOK(t, err)
	m.public = static.Public
	m.outbox = mailbox.NewOutbox(relayDir())
	m.source = mailboxSource{Path: filepath.Join(m.home, "session.jsonl"), Engine: "claude", ID: "claude:session"}
	e2eOK(t, os.WriteFile(m.source.Path, nil, 0600))
	t.Cleanup(func() { m.outbox.Close() })
	return m
}
func (m e2eMachine) collect(t *testing.T, n uint64) {
	t.Helper()
	t.Setenv("HOME", m.home)
	collectWrite(t, m.source.Path, collectRow(e2eNumber(n), time.Now().UTC().Format(time.RFC3339Nano), "private numbered reply "+e2eNumber(n)), true)
	m.rescan(t)
}
func (m e2eMachine) rescan(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", m.home)
	_, err := collectMailboxSource(m.outbox, m.source, []mailbox.Recipient{{Route: m.phone.ID, Mailbox: true, Enabled: true}}, time.Now(), mailboxCollectBudget)
	e2eOK(t, err)
}
func (m e2eMachine) send(t *testing.T) error {
	t.Helper()
	t.Setenv("HOME", m.home)
	return sendMailboxRound(context.Background(), m.c, m.token, m.outbox)
}
func (m e2eMachine) list(r *e2eRelay, after uint64) e2eBatch {
	var batch e2eBatch
	r.post("/mailbox/list", map[string]any{"id": m.c.MachineID, "phone": m.phone.ID, "token": m.mailboxToken, "after": after}, &batch, 200)
	return batch
}
func (m e2eMachine) ack(r *e2eRelay, n uint64) {
	var out struct{ Ack uint64 }
	r.post("/mailbox/ack", map[string]any{"id": m.c.MachineID, "phone": m.phone.ID, "token": m.mailboxToken, "seq": n}, &out, 200)
	if out.Ack < n {
		r.t.Fatal("ack moved backwards")
	}
}
func e2ePrivate(t *testing.T, root string) {
	t.Helper()
	e2eOK(t, filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if info.IsDir() {
			mode = 0700
		}
		if info.Mode().Perm() != mode {
			t.Errorf("nonprivate fixture file %s: %o", path, info.Mode().Perm())
		}
		return nil
	}))
}

func e2eTemp(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	e2eOK(t, os.Chmod(path, 0700))
	return path
}

// The relay and phone model must never persist decoded messages or pairing keys.
func e2eOpaque(t *testing.T, root string, forbidden ...[]byte) {
	t.Helper()
	e2eOK(t, filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, secret := range forbidden {
			if bytes.Contains(raw, secret) {
				t.Errorf("unexpected plaintext or credential in %s", path)
			}
		}
		return nil
	}))
}
