package main

import (
	"bytes"
	"database/sql"
	"os"
	"sort"
	"testing"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/mailbox"
)

type e2eEnvelope struct {
	Seq  uint64
	Data []byte
}
type e2eGap struct{ From, To uint64 }
type e2eBatch struct {
	Envelopes  []e2eEnvelope
	Tombstones []e2eGap
	Ack, High  uint64
}

// Model of mobile store.ts and sync.ts: ciphertext receipts and cursor commit
// together before ack. Keys and decrypted text exist only in memory in this model.
// The TypeScript/mobile checks separately exercise the actual phone implementation.
type e2ePhone struct {
	db   *sql.DB
	path string
}

func (p *e2ePhone) restart(t *testing.T) {
	t.Helper()
	if p.db != nil {
		e2eOK(t, p.db.Close())
	}
	f, err := os.OpenFile(p.path, os.O_CREATE|os.O_RDWR, 0600)
	e2eOK(t, err)
	e2eOK(t, f.Close())
	p.db, err = sql.Open("sqlite", p.path)
	e2eOK(t, err)
	_, err = p.db.Exec(`PRAGMA synchronous=FULL; PRAGMA temp_store=MEMORY;
 CREATE TABLE IF NOT EXISTS receipt(machine TEXT,seq INTEGER,end INTEGER,data BLOB,PRIMARY KEY(machine,seq));
 CREATE TABLE IF NOT EXISTS position(machine TEXT PRIMARY KEY,n INTEGER);`)
	e2eOK(t, err)
}
func (p *e2ePhone) position(t *testing.T, id string) uint64 {
	t.Helper()
	var n uint64
	err := p.db.QueryRow("SELECT n FROM position WHERE machine=?", id).Scan(&n)
	if err != sql.ErrNoRows {
		e2eOK(t, err)
	}
	return n
}
func (p *e2ePhone) save(t *testing.T, id string, b e2eBatch, fail bool) bool {
	t.Helper()
	tx, err := p.db.Begin()
	e2eOK(t, err)
	defer tx.Rollback()
	var pos uint64
	err = tx.QueryRow("SELECT n FROM position WHERE machine=?", id).Scan(&pos)
	if err != sql.ErrNoRows {
		e2eOK(t, err)
	}
	if b.Ack > pos {
		t.Fatal("relay ack exceeds durable receipt")
	}
	type receipt struct {
		seq, end uint64
		data     []byte
	}
	var rows []receipt
	for _, e := range b.Envelopes {
		rows = append(rows, receipt{e.Seq, e.Seq, e.Data})
	}
	for _, g := range b.Tombstones {
		rows = append(rows, receipt{g.From, g.To, nil})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].seq < rows[j].seq })
	for _, r := range rows {
		if r.end <= pos {
			if r.data != nil {
				var previous []byte
				e2eOK(t, tx.QueryRow("SELECT data FROM receipt WHERE machine=? AND seq=?", id, r.seq).Scan(&previous))
				if !bytes.Equal(previous, r.data) {
					t.Fatal("phone replay changed ciphertext")
				}
			}
			continue
		}
		if r.seq != pos+1 {
			t.Fatal("unexplained phone gap")
		}
		_, err = tx.Exec("INSERT INTO receipt VALUES(?,?,?,?)", id, r.seq, r.end, r.data)
		e2eOK(t, err)
		pos = r.end
	}
	_, err = tx.Exec("INSERT OR REPLACE INTO position VALUES(?,?)", id, pos)
	e2eOK(t, err)
	if fail {
		return false
	} // Interruption after all writes, before durable commit.
	e2eOK(t, tx.Commit())
	return true
}
func (p *e2ePhone) verify(t *testing.T, m e2eMachine, key noise.DHKey, high uint64) {
	t.Helper()
	rows, err := p.db.Query("SELECT seq,end,data FROM receipt WHERE machine=? ORDER BY seq", m.c.MachineID)
	e2eOK(t, err)
	defer rows.Close()
	expected := uint64(1)
	seen := map[string]bool{}
	for rows.Next() {
		var seq, end uint64
		var data []byte
		e2eOK(t, rows.Scan(&seq, &end, &data))
		if seq != expected {
			t.Fatal("receipt order", seq, expected)
		}
		expected = end + 1
		if data == nil {
			if seq != 13 || end != high {
				t.Fatal("unexpected visible gap", seq, end)
			}
			continue
		}
		messages, err := mailbox.Open(mailbox.Context{Machine: m.c.MachineID, Route: m.phone.ID, Sequence: seq}, key, m.public, data)
		e2eOK(t, err)
		if len(messages) != 1 {
			t.Fatal("unexpected message count")
		}
		msg := messages[0]
		if msg.ID != e2eNumber(seq) || msg.Text != "private numbered reply "+e2eNumber(seq) || msg.Conversation != m.source.ID || seen[msg.ID] {
			t.Fatal("duplicate, missing, reordered or damaged numbered message", seq)
		}
		seen[msg.ID] = true
	}
	e2eOK(t, rows.Err())
	if expected != high+1 || len(seen) != 12 {
		t.Fatal("incomplete phone history", expected, len(seen))
	}
}
