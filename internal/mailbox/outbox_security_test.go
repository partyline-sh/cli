package mailbox

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOutboxRefusesSymlinks(t *testing.T) {
	for _, suffix := range []string{"directory", "", "-journal", "-wal", "-shm"} {
		t.Run(suffix, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "outside")
			must(t, os.WriteFile(target, []byte("untouched"), 0644))
			dir := filepath.Join(root, "remote")
			path := dir
			if suffix != "directory" {
				must(t, os.Mkdir(dir, 0700))
				path = filepath.Join(dir, "outbox.sqlite"+suffix)
			}
			must(t, os.Symlink(target, path))
			o := NewOutbox(dir)
			defer o.Close()
			if err := o.Queue([]Message{outboxMessage("one")}, recipients(), nil); err == nil {
				t.Fatal("followed symlink")
			}
			b, err := os.ReadFile(target)
			must(t, err)
			if string(b) != "untouched" {
				t.Fatal("changed external store")
			}
		})
	}
}

func TestOutboxAtomicFailureAndStaleRevision(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	m := outboxMessage("one")
	must(t, o.Queue([]Message{m}, recipients(), nil))
	changed := m
	changed.Text = "different bytes"
	if err := o.Queue([]Message{outboxMessage("new"), changed}, recipients(), nil); err != ErrOutboxConflict {
		t.Fatal(err)
	}
	n, err := o.Backlog()
	must(t, err)
	if n != 2 {
		t.Fatal("partial batch persisted", n)
	}
	m.Rev = 2
	must(t, o.Queue([]Message{m}, recipients(), nil))
	m.Rev = 0
	must(t, o.Queue([]Message{m}, recipients(), nil))
	n, err = o.Backlog()
	must(t, err)
	if n != 4 {
		t.Fatal("stale revision queued", n)
	}
	var mode string
	must(t, o.db.QueryRow("PRAGMA journal_mode").Scan(&mode))
	if mode != "delete" {
		t.Fatal(mode)
	}
	var temp int
	must(t, o.db.QueryRow("PRAGMA temp_store").Scan(&temp))
	if temp != 2 {
		t.Fatal("disk temporary store")
	}
}

func TestOutboxUint64AndExhaustion(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	must(t, o.Queue([]Message{outboxMessage("one")}, recipients()[:1], nil))
	// Simulate a long-lived stream; SQLite INTEGER cannot hold the next number.
	_, err := o.db.Exec("UPDATE phones SET high=?", sequence(1<<63-1))
	must(t, err)
	must(t, o.Queue([]Message{outboxMessage("two")}, recipients()[:1], nil))
	var seq string
	must(t, o.db.QueryRow("SELECT seq FROM deliveries ORDER BY seq DESC LIMIT 1").Scan(&seq))
	if seq != sequence(1<<63) {
		t.Fatal(seq)
	}
	_, err = o.db.Exec("UPDATE phones SET high=?", sequence(^uint64(0)))
	must(t, err)
	if err = o.Queue([]Message{outboxMessage("three")}, recipients()[:1], nil); err == nil {
		t.Fatal("sequence wrapped")
	}
	n, err := o.Backlog()
	must(t, err)
	if n != 2 {
		t.Fatal("exhaustion committed partial state")
	}
}
