package mailbox

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestPushTurnAcceptanceSplitRevisionAndReplay(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(map[bool]string{true: "boundary-before-put", false: "boundary-after-put"}[before], func(t *testing.T) {
			o := NewOutbox(t.TempDir())
			defer o.Close()
			now := time.Now()
			m := outboxMessage("final")
			m.Text = strings.Repeat("long message ", 5000) // completion only after the final part
			must(t, o.Queue([]Message{m}, recipients(), nil))
			if before {
				must(t, o.FinishTurn(m.Conversation))
			}
			machine := key(t, bytes.Repeat([]byte{1}, 32))
			phone := key(t, bytes.Repeat([]byte{2}, 32))
			var last uint64
			for {
				batch, err := o.Batch("mac", "a", machine, phone.Public)
				must(t, err)
				if len(batch) == 0 {
					break
				}
				for _, e := range batch {
					ok, err := o.ClaimAlert("a", now, func(string) bool { return true })
					must(t, err)
					if ok {
						t.Fatal("alert before complete acceptance")
					}
					must(t, o.Accept("a", e.Sequence))
					last = e.Sequence
				}
			}
			if last < 2 {
				t.Fatal("fixture did not split")
			}
			if !before {
				must(t, o.FinishTurn(m.Conversation))
			}
			must(t, o.Close())
			ok, err := o.ClaimAlert("a", now, func(string) bool { return true })
			must(t, err)
			if !ok {
				t.Fatal("missing finished-turn alert")
			}
			// Repeating the boundary, acceptance and collection after a restart is safe.
			must(t, o.FinishTurn(m.Conversation))
			must(t, o.Accept("a", last))
			must(t, o.Queue([]Message{m}, recipients(), nil))
			m.Rev = 2
			m.Alert = true
			m.Text = "edited"
			must(t, o.Queue([]Message{m}, recipients(), nil))
			batch, err := o.Batch("mac", "a", machine, phone.Public)
			must(t, err)
			for _, e := range batch {
				must(t, o.Accept("a", e.Sequence))
			}
			ok, err = o.ClaimAlert("a", now.Add(2*time.Minute), func(string) bool { return true })
			must(t, err)
			if ok {
				t.Fatal("replay or edit alerted again")
			}
		})
	}
}

func TestPushGapNeverAlerts(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	m := outboxMessage("gap")
	m.Alert = true
	must(t, o.Queue([]Message{m}, recipients(), nil))
	must(t, o.Gap("a", 1))
	machine := key(t, bytes.Repeat([]byte{1}, 32))
	phone := key(t, bytes.Repeat([]byte{2}, 32))
	_, err := o.Next("mac", "a", machine, phone.Public)
	must(t, err)
	must(t, o.Accept("a", 1))
	ok, err := o.ClaimAlert("a", time.Now(), func(string) bool { return true })
	must(t, err)
	if ok {
		t.Fatal("gap alerted")
	}
}
