package mailbox

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/flynn/noise"
)

type Envelope struct {
	Sequence   uint64
	Ciphertext []byte
}

// Next seals and durably saves the oldest envelope before returning its bytes.
// After any ambiguous upload outcome, retry these exact bytes. Keys stay in RAM.
func (o *Outbox) Next(machine, phone string, local noise.DHKey, public []byte) (Envelope, error) {
	return o.nextAfter(machine, phone, local, public, 0)
}

func (o *Outbox) nextAfter(machine, phone string, local noise.DHKey, public []byte, after uint64) (Envelope, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	committed := false
	out, err := o.seal(machine, phone, local, public, after, &committed)
	o.settle(committed) // after the transaction has ended: the store has one connection
	return out, err
}

func (o *Outbox) seal(machine, phone string, local noise.DHKey, public []byte, after uint64, committed *bool) (Envelope, error) {
	var out Envelope
	if !o.exists() {
		return out, sql.ErrNoRows
	}
	if err := o.open(); err != nil {
		return out, err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var seq string
	var body, binding []byte
	next := func() error {
		return tx.QueryRow("SELECT seq,body,cipher,binding FROM deliveries WHERE phone=? AND seq>? ORDER BY seq LIMIT 1", phone, sequence(after)).Scan(&seq, &body, &out.Ciphertext, &binding)
	}
	if err = next(); err != nil {
		return out, err
	}
	// The access decision is made again here, in the transaction that seals: a delivery queued by
	// a collector that had read the list before access was turned off is removed, not sealed.
	if len(out.Ciphertext) == 0 && o.Included != nil {
		revoked, err := o.revoke(tx, phone)
		if err != nil {
			return Envelope{}, err // when it was first unanswerable is kept: it is removed after UnansweredFor
		}
		if revoked.Removed > 0 {
			if err = next(); err == sql.ErrNoRows {
				err = o.commit(tx)
				*committed = err == nil
				return Envelope{}, errorsJoinCommit(err, sql.ErrNoRows) // the removal stands
			}
			if err != nil {
				return Envelope{}, err
			}
		}
	}
	out.Sequence, err = strconv.ParseUint(seq, 10, 64)
	if err != nil {
		return out, err
	}
	contextBytes, err := (Context{machine, phone, out.Sequence}).prologue()
	if err != nil {
		return Envelope{}, err
	}
	contextBytes = append(contextBytes, local.Public...)
	contextBytes = append(contextBytes, public...)
	expected := sha256.Sum256(contextBytes)
	if len(out.Ciphertext) > 0 && !bytes.Equal(binding, expected[:]) {
		return Envelope{}, errors.New("mailbox: saved envelope belongs to different keys or machine")
	}
	if len(out.Ciphertext) == 0 {
		var m Message
		if err = json.Unmarshal(body, &m); err != nil {
			return out, err
		}
		out.Ciphertext, err = Seal(Context{machine, phone, out.Sequence}, local, public, []Message{m})
		if err != nil {
			return Envelope{}, err
		}
		if err = o.write(tx, "UPDATE deliveries SET cipher=?,binding=? WHERE phone=? AND seq=?", out.Ciphertext, expected[:], phone, seq); err != nil {
			return Envelope{}, err
		}
	}
	if err = o.commit(tx); err != nil {
		return Envelope{}, err
	}
	*committed = true
	return out, nil
}

// Accept is called only after a successful mailbox put. Never skip a pending
// envelope. Removing its plaintext and advancing acceptance commit together.
func (o *Outbox) Accept(phone string, n uint64) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return ErrOutboxOrder
	}
	if err := o.open(); err != nil {
		return err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var accepted string
	if err = tx.QueryRow("SELECT accepted FROM phones WHERE phone=?", phone).Scan(&accepted); err != nil {
		return err
	}
	if n == 0 {
		return ErrOutboxOrder
	}
	if sequence(n) <= accepted {
		return nil
	}
	var first string
	var cipher []byte
	if err = tx.QueryRow("SELECT seq,cipher FROM deliveries WHERE phone=? ORDER BY seq LIMIT 1", phone).Scan(&first, &cipher); err != nil {
		return err
	}
	if first != sequence(n) || len(cipher) == 0 {
		return ErrOutboxOrder
	}
	if err = o.write(tx, "INSERT OR IGNORE INTO alert_pending SELECT phone,conversation FROM alert_candidates WHERE phone=? AND seq=? AND ready=1", phone, first); err != nil {
		return err
	}
	if err = o.write(tx, "DELETE FROM alert_candidates WHERE phone=? AND seq=? AND ready=1", phone, first); err != nil {
		return err
	}
	// A boundary needs only the latest accepted row. Do not retain metadata for
	// every commentary/tool row when an engine has no completion marker.
	if err = o.write(tx, `DELETE FROM alert_candidates WHERE phone=? AND seq<? AND accepted=1 AND ready=0
	 AND conversation=(SELECT conversation FROM deliveries WHERE phone=? AND seq=?)`, phone, first, phone, first); err != nil {
		return err
	}
	if err = o.write(tx, "UPDATE alert_candidates SET accepted=1 WHERE phone=? AND seq=?", phone, first); err != nil {
		return err
	}
	if err = o.write(tx, "DELETE FROM deliveries WHERE phone=? AND seq=?", phone, first); err != nil {
		return err
	}
	if err = o.write(tx, "UPDATE phones SET accepted=? WHERE phone=?", first, phone); err != nil {
		return err
	}
	return o.commit(tx)
}

// Gap preserves an allocated number that cannot be sealed. Once Next has saved
// ciphertext it may already be at the relay: replacing it would violate put's
// immutable-byte rule, even when the upload response was lost.
func (o *Outbox) Gap(phone string, n uint64) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return sql.ErrNoRows
	}
	if err := o.open(); err != nil {
		return err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var body, cipher []byte
	if err = tx.QueryRow("SELECT body,cipher FROM deliveries WHERE phone=? AND seq=?", phone, sequence(n)).Scan(&body, &cipher); err != nil {
		return err
	}
	if len(cipher) != 0 {
		return errors.New("mailbox: cannot replace sealed envelope")
	}
	var m Message
	if err = json.Unmarshal(body, &m); err != nil {
		return err
	}
	if err = o.write(tx, "DELETE FROM alert_candidates WHERE phone=? AND seq=?", phone, sequence(n)); err != nil {
		return err
	}
	m.Kind = "gap"
	m.Text = ""
	m.Title = ""
	m.Part = nil
	body, err = json.Marshal(m)
	if err != nil {
		return err
	}
	if err = o.write(tx, "UPDATE deliveries SET body=? WHERE phone=? AND seq=?", body, phone, sequence(n)); err != nil {
		return err
	}
	return o.commit(tx)
}

// errorsJoinCommit is result unless the commit failed.
func errorsJoinCommit(commit, result error) error {
	if commit != nil {
		return commit
	}
	return result
}
