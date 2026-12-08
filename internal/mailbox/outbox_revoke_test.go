package mailbox

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func revokeMessage(id string) Message { // "A1" is message 1 of conversation codex:A
	return Message{V: 1, Conversation: "codex:" + id[:1], ID: id, Rev: 1, At: "2026-12-03T00:00:00Z", Kind: "agent", Text: "text of " + id}
}
func revokeQueue(t *testing.T, o *Outbox, ids ...string) {
	t.Helper()
	var messages []Message
	for _, id := range ids {
		messages = append(messages, revokeMessage(id))
	}
	must(t, o.Queue(messages, recipients(), nil))
}
func only(conversations ...string) func(string, string) (bool, error) {
	return func(c, _ string) (bool, error) {
		for _, allowed := range conversations {
			if c == "codex:"+allowed {
				return true, nil
			}
		}
		return false, nil
	}
}

// revokeState is everything that holds a sequence number, for one comparison.
func revokeState(t *testing.T, o *Outbox) string {
	t.Helper()
	_, err := o.Backlog()
	must(t, err)
	var b strings.Builder
	for _, q := range []string{
		"SELECT 'delivery', phone, seq, id, cipher IS NOT NULL FROM deliveries ORDER BY phone, seq",
		"SELECT 'alert', phone, seq, conversation, accepted FROM alert_candidates ORDER BY phone, seq",
		"SELECT 'phone', phone, high, accepted, 0 FROM phones ORDER BY phone",
	} {
		rows, err := o.db.Query(q)
		must(t, err)
		for rows.Next() {
			var kind, phone, seq, text string
			var flag int
			must(t, rows.Scan(&kind, &phone, &seq, &text, &flag))
			n, _ := strconv.Atoi(seq)
			fmt.Fprintf(&b, "%s %s %d %s %d\n", kind, phone, n, strings.TrimLeft(text, "0"), flag)
		}
		must(t, rows.Close())
	}
	return b.String()
}

const revokedState = `delivery a 1 A1 1
delivery a 2 B1 0
delivery a 3 B2 0
delivery b 1 B1 0
delivery b 2 B2 0
alert a 1 codex:A 0
alert a 2 codex:B 0
alert a 3 codex:B 0
alert b 1 codex:B 0
alert b 2 codex:B 0
phone a 3  0
phone b 2  0
`

func TestRevokeRenumbersWhatIsNotSealed(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	revokeQueue(t, o, "A1", "B1", "A2", "B2")
	sealed, err := crashNext(t, o) // phone a's first delivery is in flight
	must(t, err)

	// With every conversation included nothing is written and nothing changes.
	before := revokeState(t, o)
	for _, included := range []func(string, string) (bool, error){nil, only("A", "B")} {
		o.Included = included
		o.afterWrite = func() { t.Fatal("a revocation with everything included wrote") }
		if r, err := o.Revoke(); err != nil || r != (Revoked{}) || revokeState(t, o) != before {
			t.Fatal(r, err)
		}
		o.afterWrite = nil
	}

	o.Included = only("B")
	r, err := o.Revoke()
	must(t, err)
	if r != (Revoked{Removed: 3, InFlight: 1, NoOrigin: 3}) {
		t.Fatal(r)
	}
	if got := revokeState(t, o); got != revokedState {
		t.Fatalf("after revocation:\n%s", got)
	}
	// The sealed delivery keeps its bytes; the rest follow it without a hole and are accepted in order.
	batch, err := o.Batch("mac", "a", key(t, bytes.Repeat([]byte{1}, 32)), key(t, bytes.Repeat([]byte{2}, 32)).Public)
	must(t, err)
	if len(batch) != 3 || !bytes.Equal(batch[0].Ciphertext, sealed.Ciphertext) {
		t.Fatal(len(batch))
	}
	for i, e := range batch {
		if e.Sequence != uint64(i+1) {
			t.Fatal("hole at", i, e.Sequence)
		}
		must(t, o.Accept("a", e.Sequence))
	}
	// A new delivery takes the next number after the lowered high-water mark.
	revokeQueue(t, o, "B3")
	next, err := crashNext(t, o)
	must(t, err)
	if next.Sequence != 4 {
		t.Fatal(next.Sequence)
	}
}

// A collector that read the old list queues after the revocation has committed. The decision is
// made again where a delivery is sealed, so the revoked message is never sealed and the allowed
// one queued with it is.
func TestRevokedDeliveryIsNeverSealedWhateverTheOrder(t *testing.T) {
	o := NewOutbox(t.TempDir())
	defer o.Close()
	o.Included = only("B")
	if r, err := o.Revoke(); err != nil || r != (Revoked{}) {
		t.Fatal(r, err)
	}
	revokeQueue(t, o, "A1", "B1") // the paused collector resumes
	batch, err := o.Batch("mac", "a", key(t, bytes.Repeat([]byte{1}, 32)), key(t, bytes.Repeat([]byte{2}, 32)).Public)
	must(t, err)
	if len(batch) != 1 || batch[0].Sequence != 1 {
		t.Fatal(batch)
	}
	messages, err := Open(Context{"mac", "a", 1}, key(t, bytes.Repeat([]byte{2}, 32)), key(t, bytes.Repeat([]byte{1}, 32)).Public, batch[0].Ciphertext)
	must(t, err)
	if len(messages) != 1 || messages[0].ID != "B1" {
		t.Fatal(messages)
	}
	for _, line := range strings.Split(revokeState(t, o), "\n") {
		if strings.HasPrefix(line, "delivery a") && strings.Contains(line, " A") {
			t.Fatal("the revoked delivery is still queued for the phone that was sealed for:", line)
		}
	}
	// When the only thing left to seal is revoked, the removal still stands.
	revokeQueue(t, o, "A2")
	if batch, err = o.Batch("mac", "b", key(t, bytes.Repeat([]byte{1}, 32)), key(t, bytes.Repeat([]byte{2}, 32)).Public); err != nil || len(batch) != 1 {
		t.Fatal(batch, err)
	}
	if _, err = o.Batch("mac", "a", key(t, bytes.Repeat([]byte{1}, 32)), key(t, bytes.Repeat([]byte{2}, 32)).Public); err != nil {
		t.Fatal(err)
	}
	if state := revokeState(t, o); strings.Contains(state, "A2") || strings.Contains(state, "A1") {
		t.Fatal(state)
	}
	// Turning access back on does not bring a removed message back; a new one is delivered.
	o.Included = only("A", "B")
	revokeQueue(t, o, "A1", "A2", "A3")
	if state := revokeState(t, o); strings.Contains(state, "A1") || strings.Contains(state, "A2") || !strings.Contains(state, "delivery a 2 A3 0") {
		t.Fatal(state)
	}
}

// A process that dies between any two writes of a revocation leaves every phone's queue as it
// was before or as it is after, never in between.
func TestRevokeCrashLeavesTheQueueWhole(t *testing.T) {
	if dir := os.Getenv("PTLN_OUTBOX_REVOKE_DIR"); dir != "" {
		o := NewOutbox(dir)
		o.Included = only("B")
		remaining, _ := strconv.Atoi(os.Getenv("PTLN_OUTBOX_CRASH_AT"))
		o.afterWrite = func() {
			if remaining--; remaining == 0 {
				os.Exit(77)
			}
		}
		_, err := o.Revoke()
		must(t, err)
		os.Exit(0)
	}
	for boundary := 1; ; boundary++ {
		dir := t.TempDir()
		o := NewOutbox(dir)
		revokeQueue(t, o, "A1", "B1", "A2", "B2")
		_, err := crashNext(t, o)
		must(t, err)
		before := revokeState(t, o)
		must(t, o.Close())
		cmd := exec.Command(os.Args[0], "-test.run=^TestRevokeCrashLeavesTheQueueWhole$")
		cmd.Env = append(os.Environ(), "PTLN_OUTBOX_REVOKE_DIR="+dir, "PTLN_OUTBOX_CRASH_AT="+strconv.Itoa(boundary), "HOME="+t.TempDir())
		output, err := cmd.CombinedOutput()
		if e, ok := err.(*exec.ExitError); err != nil && (!ok || e.ExitCode() != 77) {
			t.Fatalf("boundary %d: %v %s", boundary, err, output)
		}
		o = NewOutbox(dir)
		got := revokeState(t, o)
		must(t, o.Close())
		if got != before && got != revokedState {
			t.Fatalf("boundary %d left the queue in between:\n%s", boundary, got)
		}
		if err == nil {
			if got != revokedState {
				t.Fatal("a completed revocation did not take effect")
			}
			t.Logf("whole at every one of %d write boundaries", boundary-1)
			return
		}
		if boundary > 40 {
			t.Fatal("missing crash boundary limit")
		}
	}
}
