package mailbox

import (
	"path/filepath"
	"testing"
	"time"
)

func TestOutboxCollectIdleDoesNotWrite(t *testing.T) {
	o := NewOutbox(filepath.Join(t.TempDir(), "relay"))
	defer o.Close()
	state := []byte(`{"Offset":1}`)
	if err := o.CollectSave("source", state, "session", "hash"); err != nil {
		t.Fatal(err)
	}
	o.afterWrite = func() { t.Fatal("idle collector wrote or committed") }
	for i := 0; i < 3; i++ {
		if _, err := o.CollectState("source"); err != nil {
			t.Fatal(err)
		}
		if _, err := o.CollectReady("source", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := o.CollectSave("source", state, "session", ""); err != nil {
			t.Fatal(err)
		}
		if err := o.CollectAttempt("source", time.Now(), false); err != nil {
			t.Fatal(err)
		}
		if err := o.CollectPruneErrors([]string{"source"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOutboxCollectPrunesStateAndHashes(t *testing.T) {
	o := NewOutbox(filepath.Join(t.TempDir(), "relay"))
	defer o.Close()
	for _, source := range []string{"kept", "aged"} {
		if err := o.CollectSave(source, []byte(`{}`), source, "hash"); err != nil {
			t.Fatal(err)
		}
		if _, err := o.CollectTime(Message{Conversation: source, ID: "id", Kind: "user", Text: "text"}, time.Now(), false); err != nil {
			t.Fatal(err)
		}
	}
	if err := o.CollectPruneErrors([]string{"kept"}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"collect_state", "collect_sources", "collect_seen", "collect_times"} {
		var n int
		if err := o.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 1 {
			t.Fatal(table, n, err)
		}
	}
}
