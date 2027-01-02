package mailbox

import (
	"database/sql"
	"time"
)

// CollectTime persists a record's first-read clock before Queue. Only metadata
// and text hashes are retained here. Rewrites reuse a matching old clock; equal
// no-ID text can be ambiguous, just as with the collector's rewrite fingerprint.
func (o *Outbox) CollectTime(m Message, now time.Time, rewrite bool) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return "", err
	}
	hash := digest(m.Text)
	var at string
	err := o.db.QueryRow("SELECT at FROM collect_times WHERE conversation=? AND id=? AND kind=? AND hash=?", m.Conversation, m.ID, m.Kind, hash).Scan(&at)
	if err == nil {
		return at, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	at = now.UTC().Format(time.RFC3339Nano)
	if rewrite {
		var previous string
		err = o.db.QueryRow("SELECT at FROM collect_times WHERE conversation=? AND kind=? AND hash=? ORDER BY at LIMIT 1", m.Conversation, m.Kind, hash).Scan(&previous)
		if err == nil {
			at = previous
		} else if err != sql.ErrNoRows {
			return "", err
		}
	}
	tx, err := o.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err = o.write(tx, "INSERT INTO collect_times VALUES(?,?,?,?,?)", m.Conversation, m.ID, m.Kind, hash, at); err != nil {
		return "", err
	}
	return at, o.commit(tx)
}
