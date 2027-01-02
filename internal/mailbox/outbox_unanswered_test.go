package mailbox

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

// A delivery whose origin cannot be answered is never sealed. It holds the phone's queue only
// for UnansweredFor: then it is removed with the renumbering, reported once, and the delivery
// behind it is sealed with the next number.
func TestUnanswerableDeliveryIsRemovedAfterItsWait(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	clock := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	o.Now = func() time.Time { return clock }
	var reported []string
	o.Unanswered = func(conversation string) { reported = append(reported, conversation) }
	o.Included = func(_, origin string) (bool, error) {
		if origin == "/unanswerable" {
			return false, errors.New("the boundary cannot be answered")
		}
		return true, nil
	}
	stuck, after := revokeMessage("A1"), revokeMessage("B1")
	stuck.Origin, after.Origin = "/unanswerable", "/outside"
	must(t, o.Queue([]Message{stuck, after}, recipients(), nil))
	next := func() (Envelope, error) {
		return o.Next("mac", "a", key(t, bytes.Repeat([]byte{1}, 32)), key(t, bytes.Repeat([]byte{2}, 32)).Public)
	}

	for _, wait := range []time.Duration{0, time.Minute, UnansweredFor - time.Second} {
		clock = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).Add(wait)
		if e, err := next(); err == nil || len(e.Ciphertext) != 0 {
			t.Fatalf("after %v: sealed %d, err %v", wait, e.Sequence, err)
		}
		if state := revokeState(t, o); !strings.Contains(state, "delivery a 1 A1 0") || len(reported) != 0 {
			t.Fatalf("after %v the unanswered delivery was not kept unsealed:\n%s%v", wait, state, reported)
		}
	}

	clock = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).Add(UnansweredFor)
	e, err := next()
	must(t, err)
	if e.Sequence != 1 {
		t.Fatal("hole:", e.Sequence)
	}
	messages, err := Open(Context{"mac", "a", 1}, key(t, bytes.Repeat([]byte{2}, 32)), key(t, bytes.Repeat([]byte{1}, 32)).Public, e.Ciphertext)
	must(t, err)
	if len(messages) != 1 || messages[0].ID != "B1" {
		t.Fatal(messages)
	}
	if strings.Join(reported, ",") != "codex:A" {
		t.Fatal(reported)
	}
	// Revoke counts the same removal for the other phone, and the record of the wait is gone.
	r, err := o.Revoke()
	must(t, err)
	if r != (Revoked{Removed: 1, Unanswered: 1}) {
		t.Fatal(r)
	}
	var waits int
	must(t, o.db.QueryRow("SELECT count(*) FROM undecided").Scan(&waits))
	if waits != 0 {
		t.Fatal(waits)
	}
}

// An answer after a wait clears it: a later failure waits the whole time again.
func TestAnsweredDeliveryWaitsAfresh(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	clock := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	o.Now = func() time.Time { return clock }
	failing := true
	o.Included = func(string, string) (bool, error) {
		if failing {
			return false, errors.New("unknown")
		}
		return true, nil
	}
	m := revokeMessage("A1")
	m.Origin = "/somewhere"
	must(t, o.Queue([]Message{m}, recipients(), nil))
	if _, err := o.Revoke(); err == nil {
		t.Fatal("an unanswerable origin was decided")
	}
	failing = false
	clock = clock.Add(UnansweredFor - time.Minute)
	if _, err := o.Revoke(); err != nil {
		t.Fatal(err)
	}
	failing = true
	clock = clock.Add(2 * time.Minute) // past the first failure's wait, not the second's
	if r, err := o.Revoke(); err == nil || r.Removed != 0 {
		t.Fatal("removed on a wait that an answer had cleared", r, err)
	}
}
