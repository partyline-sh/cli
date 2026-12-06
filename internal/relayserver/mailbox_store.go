package relayserver

import (
	"database/sql"
	"time"
)

const mailboxRetention = 30 * 24 * time.Hour
const mailboxCapacity = 100_000_000

// The existing private registry is the only mailbox store. Cascades make device
// revocation atomic with removal of ciphertext, positions and the token digest.
const mailboxSchema = `
CREATE TABLE IF NOT EXISTS mailbox (
 machine TEXT, phone TEXT, ack INTEGER NOT NULL DEFAULT 0,
 high INTEGER NOT NULL DEFAULT 0, lost INTEGER NOT NULL DEFAULT 0, digest TEXT,
 bytes INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(machine,phone),
 FOREIGN KEY(machine,phone) REFERENCES devices(machine,phone) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS mailbox_envelopes (
 machine TEXT, phone TEXT, seq INTEGER, data TEXT NOT NULL, size INTEGER NOT NULL,
 at INTEGER NOT NULL, PRIMARY KEY(machine,phone,seq),
 FOREIGN KEY(machine,phone) REFERENCES mailbox(machine,phone) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS mailbox_failures (
 id TEXT PRIMARY KEY, until INTEGER NOT NULL
) WITHOUT ROWID;`

type mailboxPosition struct{ Ack, High, Lost, Bytes int64 }
type mailboxEnvelope struct {
	Seq  int64  `json:"seq"`
	Data string `json:"data"`
	size int64
}

func mailboxState(tx *sql.Tx, id, phone string) (mailboxPosition, error) {
	var p mailboxPosition
	err := tx.QueryRow("SELECT ack,high,lost,bytes FROM mailbox WHERE machine=? AND phone=?", id, phone).Scan(&p.Ack, &p.High, &p.Lost, &p.Bytes)
	if err == sql.ErrNoRows {
		err = nil
	}
	return p, err
}

// Evict only prefixes; a single durable lost position describes every tombstone.
// Healthy mailboxes need only their first envelope, not a full history scan.
func sweepMailboxes(tx *sql.Tx, now time.Time) error {
	rows, err := tx.Query(`SELECT m.machine,m.phone,m.bytes,e.at FROM mailbox m JOIN mailbox_envelopes e
 ON e.machine=m.machine AND e.phone=m.phone AND e.seq=(
 SELECT seq FROM mailbox_envelopes WHERE machine=m.machine AND phone=m.phone ORDER BY seq LIMIT 1)`)
	if err != nil {
		return err
	}
	type head struct {
		id, phone string
		bytes, at int64
	}
	var heads []head
	for rows.Next() {
		var h head
		if err = rows.Scan(&h.id, &h.phone, &h.bytes, &h.at); err != nil {
			rows.Close()
			return err
		}
		heads = append(heads, h)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, h := range heads {
		var lost int64
		for h.bytes > mailboxCapacity || h.at <= now.Add(-mailboxRetention).UnixMilli() {
			var seq, size int64
			err = tx.QueryRow("SELECT seq,size,at FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq>? ORDER BY seq LIMIT 1", h.id, h.phone, lost).Scan(&seq, &size, &h.at)
			if err == sql.ErrNoRows {
				break
			}
			if err != nil {
				return err
			}
			if h.bytes <= mailboxCapacity && h.at > now.Add(-mailboxRetention).UnixMilli() {
				break
			}
			h.bytes -= size
			lost = seq
		}
		if lost == 0 {
			continue
		}
		if _, err = tx.Exec("UPDATE mailbox SET lost=MAX(lost,?),bytes=? WHERE machine=? AND phone=?", lost, h.bytes, h.id, h.phone); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq<=?", h.id, h.phone, lost); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM mailbox_failures WHERE until<=?", now.UnixMilli())
	return err
}
