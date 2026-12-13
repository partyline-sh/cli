package mailbox

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
)

// Recipient is trusted pairing state, never values supplied by an upload request.
// Both flags are required; old peers cannot cause plaintext retention.
type Recipient struct {
	Route            string
	Mailbox, Enabled bool
}

// Queue atomically saves a batch, consecutive per-phone numbers, and delivery
// state. A repeat after commit allocates nothing, even after mailbox acceptance.
// Each part gets a number. Revisions are immutable; stale revisions are ignored.
func (o *Outbox) Queue(messages []Message, phones []Recipient, excluded []string) error {
	routes := []string{}
	seen := map[string]bool{}
	for _, p := range phones {
		if p.Mailbox && p.Enabled && !seen[p.Route] {
			if _, err := (Context{Machine: "queue", Route: p.Route, Sequence: 1}).prologue(); err != nil {
				return err
			}
			routes = append(routes, p.Route)
			seen[p.Route] = true
		}
	}
	if len(routes) == 0 {
		return nil
	}
	blocked := map[string]bool{}
	for _, s := range excluded {
		blocked[s] = true
	}
	var keep []Message
	var parts [][]Message
	for _, m := range messages {
		if blocked[m.Conversation] {
			continue
		}
		split, err := Split(m)
		if err != nil {
			return err
		}
		keep = append(keep, m)
		parts = append(parts, split)
	}
	if len(keep) == 0 {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, m := range keep {
		body, _ := json.Marshal(m)
		hash := sha256.Sum256(body)
		var old []byte
		err = tx.QueryRow("SELECT hash FROM messages WHERE conversation=? AND id=? AND rev=?", m.Conversation, m.ID, m.Rev).Scan(&old)
		if err == nil {
			if !bytes.Equal(old, hash[:]) {
				return ErrOutboxConflict
			}
			continue
		}
		if err != sql.ErrNoRows {
			return err
		}
		var latest int64
		if err = tx.QueryRow("SELECT COALESCE(MAX(rev),-1) FROM messages WHERE conversation=? AND id=?", m.Conversation, m.ID).Scan(&latest); err != nil {
			return err
		}
		if latest > int64(m.Rev) {
			continue
		}
		if err = o.write(tx, "INSERT INTO messages VALUES(?,?,?,?)", m.Conversation, m.ID, m.Rev, hash[:]); err != nil {
			return err
		}
		for _, route := range routes {
			if err = o.write(tx, "INSERT OR IGNORE INTO phones VALUES(?,?,?)", route, sequence(0), sequence(0)); err != nil {
				return err
			}
			var high string
			if err = tx.QueryRow("SELECT high FROM phones WHERE phone=?", route).Scan(&high); err != nil {
				return err
			}
			n, e := strconv.ParseUint(high, 10, 64)
			if e != nil {
				return e
			}
			for _, part := range parts[i] {
				if n == ^uint64(0) {
					return errors.New("mailbox: sequence exhausted")
				}
				n++
				b, _ := json.Marshal(part)
				if err = o.write(tx, "INSERT INTO deliveries(phone,seq,conversation,id,rev,body,origin) VALUES(?,?,?,?,?,?,?)", route, sequence(n), m.Conversation, m.ID, m.Rev, b, m.Origin); err != nil {
					return err
				}
			}
			if (m.Alert || m.Kind == "agent") && m.Rev <= 1 {
				if err = o.write(tx, "INSERT INTO alert_candidates VALUES(?,?,?,0,?)", route, sequence(n), m.Conversation, m.Alert); err != nil {
					return err
				}
			}
			if err = o.write(tx, "UPDATE phones SET high=? WHERE phone=?", sequence(n), route); err != nil {
				return err
			}
		}
	}
	return o.commit(tx)
}
