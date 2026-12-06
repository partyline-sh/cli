package mailbox

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func outboxMessage(id string) Message {
	return Message{V: 1, Conversation: "codex:session", ID: id, Rev: 1, At: "2026-12-03T00:00:00Z", Kind: "agent", Text: "private message"}
}
func recipients() []Recipient { return []Recipient{{"a", true, true}, {"b", true, true}} }
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestOutboxOptInExclusionsAndPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "remote")
	o := NewOutbox(dir)
	defer o.Close()
	m := outboxMessage("one")
	for _, phones := range [][]Recipient{nil, {{Route: "old", Enabled: true}}, {{Route: "off", Mailbox: true}}} {
		must(t, o.Queue([]Message{m}, phones, nil))
	}
	must(t, o.Queue([]Message{m}, recipients(), []string{m.Conversation}))
	n, err := o.Backlog()
	must(t, err)
	if n != 0 {
		t.Fatal(n)
	}
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("disabled queue created storage", err)
	}
	checkModes := func() {
		must(t, filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			want := os.FileMode(0600)
			if info.IsDir() {
				want = 0700
			}
			if info.Mode().Perm() != want {
				t.Fatalf("%s: %o", path, info.Mode().Perm())
			}
			return nil
		}))
	}
	o.afterWrite = checkModes
	must(t, o.Queue([]Message{m}, recipients(), nil))
	checkModes()
}

func TestOutboxRetryRevisionAndPhoneOrder(t *testing.T) {
	dir := t.TempDir()
	o := NewOutbox(dir)
	m := outboxMessage("one")
	must(t, o.Queue([]Message{m, outboxMessage("two")}, recipients(), nil))
	machine := key(t, bytes.Repeat([]byte{1}, 32))
	phone := key(t, bytes.Repeat([]byte{2}, 32))
	first, err := o.Next("mac", "a", machine, phone.Public)
	must(t, err)
	if _, err := o.Next("another-mac", "a", machine, phone.Public); err == nil {
		t.Fatal("reused wrong machine context")
	}
	if _, err := o.Next("mac", "a", machine, machine.Public); err == nil {
		t.Fatal("reused wrong phone key")
	}
	if first.Sequence != 1 {
		t.Fatal(first)
	}
	must(t, o.Close())
	o = NewOutbox(dir)
	defer o.Close()
	again, err := o.Next("mac", "a", machine, phone.Public)
	must(t, err)
	if !bytes.Equal(first.Ciphertext, again.Ciphertext) {
		t.Fatal("retry changed bytes")
	}
	if err = o.Gap("a", 1); err == nil {
		t.Fatal("replaced possible upload")
	}
	if err = o.Accept("a", 2); !errors.Is(err, ErrOutboxOrder) {
		t.Fatal(err)
	}
	must(t, o.Accept("a", 1))
	must(t, o.Accept("a", 1))
	must(t, o.Queue([]Message{m}, recipients(), nil))
	m.Text = "conflicting"
	if err = o.Queue([]Message{m}, recipients(), nil); !errors.Is(err, ErrOutboxConflict) {
		t.Fatal(err)
	}
	m.Rev = 2
	must(t, o.Queue([]Message{m}, recipients(), nil))
	next, err := o.Next("mac", "a", machine, phone.Public)
	must(t, err)
	if next.Sequence != 2 {
		t.Fatal(next.Sequence)
	}
	other, err := o.Next("mac", "b", machine, phone.Public)
	must(t, err)
	if other.Sequence != 1 {
		t.Fatal(other.Sequence)
	}
	n, err := o.Backlog()
	must(t, err)
	if n != 5 {
		t.Fatal(n)
	}
}

func TestOutboxPartsGapAndPlaintextRemoval(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	m := outboxMessage("large")
	m.Text = strings.Repeat("word ", 9000)
	parts, err := Split(m)
	must(t, err)
	must(t, o.Queue([]Message{m}, recipients()[:1], nil))
	machine := key(t, bytes.Repeat([]byte{1}, 32))
	phone := key(t, bytes.Repeat([]byte{2}, 32))
	must(t, o.Gap("a", 1))
	for i := range parts {
		env, err := o.Next("mac", "a", machine, phone.Public)
		must(t, err)
		if env.Sequence != uint64(i+1) {
			t.Fatal(env.Sequence)
		}
		rows, err := Open(Context{"mac", "a", env.Sequence}, phone, machine.Public, env.Ciphertext)
		must(t, err)
		if i == 0 && (rows[0].Kind != "gap" || rows[0].Text != "" || rows[0].Part != nil) {
			t.Fatal("invalid gap")
		}
		must(t, o.Accept("a", env.Sequence))
	}
	_, err = o.Next("mac", "a", machine, phone.Public)
	if err != sql.ErrNoRows {
		t.Fatal(err)
	}
	var count int
	must(t, o.db.QueryRow("SELECT COUNT(*) FROM deliveries").Scan(&count))
	if count != 0 {
		t.Fatal("accepted plaintext retained")
	}
	must(t, o.Queue([]Message{m}, recipients()[:1], nil))
	n, err := o.Backlog()
	must(t, err)
	if n != 0 {
		t.Fatal("accepted message requeued")
	}
}

func TestOutboxConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	seed := NewOutbox(dir)
	must(t, seed.Queue([]Message{outboxMessage("seed")}, recipients(), nil))
	must(t, seed.Close())
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o := NewOutbox(dir)
			defer o.Close()
			if err := o.Queue([]Message{outboxMessage("repeat")}, recipients(), nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	o := NewOutbox(dir)
	defer o.Close()
	n, err := o.Backlog()
	must(t, err)
	if n != 4 {
		t.Fatal(n)
	}
}
