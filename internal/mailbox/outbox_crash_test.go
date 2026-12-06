package mailbox

import (
	"bytes"
	"database/sql"
	"os"
	"os/exec"
	"strconv"
	"testing"
)

// Each subprocess exits without closing SQLite between successive SQL writes.
// Rollback journals and committed state are then recovered by a new connection.
func TestOutboxCrashRecovery(t *testing.T) {
	if op := os.Getenv("PTLN_OUTBOX_CRASH_OP"); op != "" {
		o := NewOutbox(os.Getenv("PTLN_OUTBOX_CRASH_DIR"))
		remaining, _ := strconv.Atoi(os.Getenv("PTLN_OUTBOX_CRASH_AT"))
		o.afterWrite = func() {
			remaining--
			if remaining == 0 {
				os.Exit(77)
			}
		}
		crashOperation(t, o, op)
		os.Exit(0)
	}
	for _, op := range []string{"queue", "seal", "accept", "gap"} {
		for boundary := 1; ; boundary++ {
			dir := t.TempDir()
			o := NewOutbox(dir)
			if op != "queue" {
				must(t, o.Queue([]Message{outboxMessage("one"), outboxMessage("two")}, recipients(), nil))
			}
			if op == "accept" {
				_, err := crashNext(t, o)
				must(t, err)
			}
			must(t, o.Close())
			cmd := exec.Command(os.Args[0], "-test.run=^TestOutboxCrashRecovery$")
			cmd.Env = append(os.Environ(), "PTLN_OUTBOX_CRASH_OP="+op, "PTLN_OUTBOX_CRASH_DIR="+dir, "PTLN_OUTBOX_CRASH_AT="+strconv.Itoa(boundary), "HOME="+t.TempDir())
			output, err := cmd.CombinedOutput()
			complete := err == nil
			if !complete {
				if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 77 {
					t.Fatalf("%s/%d: %v %s", op, boundary, err, output)
				}
			}
			o = NewOutbox(dir)
			before, err := o.Backlog()
			must(t, err)
			if op == "queue" && before != 0 && before != 4 {
				t.Fatal("partial queue survived", before)
			}
			if op == "accept" && before != 3 && before != 4 {
				t.Fatal("partial acceptance survived", before)
			}
			var saved []byte
			if before > 0 {
				must(t, o.db.QueryRow("SELECT cipher FROM deliveries WHERE phone='a' ORDER BY seq LIMIT 1").Scan(&saved))
			}

			// Retry every operation, including an ambiguous committed acceptance.
			crashOperation(t, o, op)
			n, err := o.Backlog()
			must(t, err)
			want := int64(4)
			if op == "accept" {
				want = 3
			}
			if n != want {
				t.Fatalf("%s/%d backlog=%d", op, boundary, n)
			}
			first, err := crashNext(t, o)
			if op != "accept" && len(saved) > 0 && !bytes.Equal(saved, first.Ciphertext) {
				t.Fatal("recovery changed sealed bytes")
			}

			must(t, err)
			wantSeq := uint64(1)
			if op == "accept" {
				wantSeq = 2
			}
			if first.Sequence != wantSeq {
				t.Fatal("reordered", op, boundary, first.Sequence)
			}
			// All phones retain the same order and all already committed numbers.
			var count int
			must(t, o.db.QueryRow("SELECT COUNT(*) FROM deliveries WHERE phone='b' AND seq IN (?,?)", sequence(1), sequence(2)).Scan(&count))
			if count != 2 {
				t.Fatal("other phone lost data")
			}
			must(t, o.Close())
			if complete {
				t.Logf("%s: recovered at every one of %d write boundaries", op, boundary-1)
				break
			}
			if boundary > 20 {
				t.Fatal("missing crash boundary limit")
			}
		}
	}
}

func crashNext(t *testing.T, o *Outbox) (Envelope, error) {
	return o.Next("mac", "a", key(t, bytes.Repeat([]byte{1}, 32)), key(t, bytes.Repeat([]byte{2}, 32)).Public)
}
func crashOperation(t *testing.T, o *Outbox, op string) {
	t.Helper()
	switch op {
	case "queue":
		must(t, o.Queue([]Message{outboxMessage("one"), outboxMessage("two")}, recipients(), nil))
	case "seal":
		_, err := crashNext(t, o)
		must(t, err)
	case "accept":
		must(t, o.Accept("a", 1))
	case "gap":
		must(t, o.Gap("a", 1))
	default:
		t.Fatal(sql.ErrNoRows)
	}
}
