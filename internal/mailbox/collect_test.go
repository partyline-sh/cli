package mailbox

import (
	"path/filepath"
	"testing"
	"time"
)

func TestOutboxCollectMethodsOpenIndependently(t *testing.T) {
	tests := map[string]func(*Outbox) error{
		"seen": func(o *Outbox) error { _, err := o.CollectSeen("session", "hash"); return err },
		"save": func(o *Outbox) error { return o.CollectSave("source", []byte(`{}`), "session", "hash") },
		"revision": func(o *Outbox) error {
			_, err := o.CollectRevision(Message{Conversation: "session", ID: "one"})
			return err
		},
		"error": func(o *Outbox) error { return o.CollectAttempt("source", time.Now(), true) },
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			o := NewOutbox(filepath.Join(t.TempDir(), "relay"))
			defer o.Close()
			if err := run(o); err != nil {
				t.Fatal(err)
			}
		})
	}
}
