package mailbox

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
)

// Collector offsets, hashes and bounded record prefixes live in the private outbox.
// Save it after Queue: a crash between commits repeats Queue's stable IDs.
func (o *Outbox) CollectState(source string) ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return nil, err
	}
	var b []byte
	err := o.db.QueryRow("SELECT state FROM collect_state WHERE source=?", source).Scan(&b)
	if err == sql.ErrNoRows {
		err = nil
	}
	return b, err
}

func (o *Outbox) CollectSeen(conversation, fingerprint string) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return false, err
	}
	var n int
	err := o.db.QueryRow("SELECT COUNT(*) FROM collect_seen WHERE conversation=? AND fingerprint=?", conversation, fingerprint).Scan(&n)
	return n != 0, err
}

func (o *Outbox) CollectSave(source string, state []byte, conversation, fingerprint string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return err
	}
	if fingerprint == "" {
		var old []byte
		err := o.db.QueryRow("SELECT state FROM collect_state WHERE source=?", source).Scan(&old)
		if err == nil && bytes.Equal(old, state) {
			return nil
		}
		if err != nil && err != sql.ErrNoRows {
			return err
		}
	}
	tx, err := o.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if fingerprint != "" {
		if err = o.write(tx, "INSERT OR IGNORE INTO collect_seen VALUES(?,?)", conversation, fingerprint); err != nil {
			return err
		}
	}
	if err = o.write(tx, "INSERT OR REPLACE INTO collect_sources VALUES(?,?)", source, conversation); err != nil {
		return err
	}
	if err = o.write(tx, "INSERT OR REPLACE INTO collect_state VALUES(?,?)", source, state); err != nil {
		return err
	}
	return o.commit(tx)
}

// CollectRevision preserves native IDs when an append edits a saved message.
func (o *Outbox) CollectRevision(m Message) (uint64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return 0, err
	}
	var rev uint64
	var old []byte
	err := o.db.QueryRow("SELECT rev,hash FROM messages WHERE conversation=? AND id=? ORDER BY rev DESC LIMIT 1", m.Conversation, m.ID).Scan(&rev, &old)
	if err == sql.ErrNoRows {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	m.Rev = rev
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	if bytes.Equal(h[:], old) {
		return rev, nil
	}
	return rev + 1, nil
}
