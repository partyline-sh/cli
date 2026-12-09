package relayserver

import "database/sql"

// Capacity eviction and its tombstone commit with the upload, never later.
func trimMailbox(tx *sql.Tx, id, phone string, bytes int64) error {
	var lost int64
	for bytes > mailboxCapacity {
		var seq, size int64
		if err := tx.QueryRow("SELECT seq,size FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq>? ORDER BY seq LIMIT 1", id, phone, lost).Scan(&seq, &size); err != nil {
			return err
		}
		lost = seq
		bytes -= size
	}
	if lost == 0 {
		return nil
	}
	if _, err := tx.Exec("UPDATE mailbox SET lost=MAX(lost,?),bytes=? WHERE machine=? AND phone=?", lost, bytes, id, phone); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM mailbox_envelopes WHERE machine=? AND phone=? AND seq<=?", id, phone, lost)
	return err
}
