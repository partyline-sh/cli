package mailbox

import (
	"database/sql"
	"strconv"
	"time"
)

// Revoked is what a revocation did: deliveries removed before they were sealed, and deliveries
// of the same conversations that were already sealed and are still sent. Of those removed,
// NoOrigin had no origin recorded (queued by a version that recorded none) and Unanswered were
// removed because Included could not answer for them for UnansweredFor.
type Revoked struct{ Removed, InFlight, NoOrigin, Unanswered int }

// UnansweredFor is how long a delivery waits on an Included that returns an error. An error
// means the answer is not known: the delivery is never sealed, and nothing behind it is sent
// meanwhile. One delivery must not hold a phone's mailbox for ever, so after this long it is
// removed like any delivery that is not included, and the queue moves on.
const UnansweredFor = 10 * time.Minute

func (o *Outbox) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// settle runs after a pass's transaction has ended: it records when each unanswered delivery was
// first asked about, clears the record of those answered since, and reports the ones removed.
func (o *Outbox) settle(committed bool) {
	for _, k := range o.waiting {
		_, _ = o.db.Exec("INSERT OR IGNORE INTO undecided VALUES(?,?,?)", k[0], k[1], o.now().Unix())
	}
	for _, k := range o.answered {
		_, _ = o.db.Exec("DELETE FROM undecided WHERE conversation=? AND origin=?", k[0], k[1])
	}
	if committed && len(o.dropped) > 0 {
		// A wait ends with the last delivery it held: a later one from the same place waits afresh.
		_, _ = o.db.Exec("DELETE FROM undecided WHERE NOT EXISTS (SELECT 1 FROM deliveries d WHERE d.conversation=undecided.conversation AND d.origin=undecided.origin)")
		for _, conversation := range o.dropped {
			if o.Unanswered != nil {
				o.Unanswered(conversation)
			}
		}
	}
	o.waiting, o.answered, o.dropped = nil, nil, nil
}

// A delivery gets its number when it is queued and is sealed later, oldest first, and the relay
// accepts only the next number. So a queued delivery cannot simply be dropped: the numbers after
// it would never be accepted. Revocation therefore removes every queued, unsealed delivery whose
// delivery is not included and renumbers the unsealed deliveries after it, in one
// transaction, together with everything else that holds one of those numbers:
//
//   - deliveries.seq, the number itself;
//   - phones.high, the last number given out, which is lowered by the number removed;
//   - alert_candidates.seq, which names the delivery an alert waits on: removed with a removed
//     delivery, renumbered with a renumbered one.
//
// phones.accepted and a sealed row are never touched. A sealed row's number is bound into its
// ciphertext and may already be at the relay, which refuses different bytes at a number it has
// seen; it is sent as sealed until acknowledged (it is in flight). alert_pending, alert_recent
// and alert_days hold no number.
//
// The removed message stays in the messages table, so Queue never queues it again: what was
// removed while access was off is gone from the mailbox for good.

// Revoke applies Included to every phone's queue now. With Included nil it does nothing.
func (o *Outbox) Revoke() (Revoked, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var total Revoked
	if o.Included == nil || !o.exists() {
		return total, nil
	}
	if err := o.open(); err != nil {
		return total, err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return total, err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT phone FROM phones ORDER BY phone")
	if err != nil {
		return total, err
	}
	var phones []string
	for rows.Next() {
		var phone string
		if err = rows.Scan(&phone); err != nil {
			rows.Close()
			return total, err
		}
		phones = append(phones, phone)
	}
	if err = rows.Close(); err != nil {
		return total, err
	}
	for _, phone := range phones {
		r, err := o.revoke(tx, phone)
		if err != nil {
			_ = tx.Rollback()
			o.settle(false) // after the transaction has ended: the store has one connection
			return Revoked{}, err
		}
		total.Removed += r.Removed
		total.InFlight += r.InFlight
		total.NoOrigin += r.NoOrigin
		total.Unanswered += r.Unanswered
	}
	if total.Removed == 0 {
		_ = tx.Rollback()
		o.settle(false)
		return total, nil // nothing written
	}
	err = o.commit(tx)
	o.settle(err == nil)
	return total, err
}

// revoke is the single place a delivery is removed for access. It runs inside the caller's
// transaction: Revoke's, or the one that is about to seal (nextAfter), so no delivery whose
// conversation is not included at that moment can be sealed, whatever order a collector, a
// revocation and the sender ran in.
func (o *Outbox) revoke(tx *sql.Tx, phone string) (Revoked, error) {
	var out Revoked
	type row struct {
		seq, conversation, origin string
		sealed                    bool
	}
	rows, err := tx.Query("SELECT seq,conversation,origin,cipher IS NOT NULL AND length(cipher)>0 FROM deliveries WHERE phone=? ORDER BY seq", phone)
	if err != nil {
		return out, err
	}
	var queue []row
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.seq, &r.conversation, &r.origin, &r.sealed); err != nil {
			rows.Close()
			return out, err
		}
		queue = append(queue, r)
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	decided, expired := map[[2]string]bool{}, map[[2]string]bool{}
	included := func(r row) (bool, error) {
		key := [2]string{r.conversation, r.origin}
		if ok, known := decided[key]; known {
			return ok, nil
		}
		var since int64
		waited := tx.QueryRow("SELECT since FROM undecided WHERE conversation=? AND origin=?", key[0], key[1]).Scan(&since) == nil
		ok, err := o.Included(r.conversation, r.origin)
		switch {
		case err == nil:
			decided[key] = ok
			if waited {
				o.answered = append(o.answered, key)
			}
		case waited && o.now().Sub(time.Unix(since, 0)) >= UnansweredFor:
			decided[key], expired[key] = false, true // unanswerable for too long: removed, not sent
			return false, nil
		default:
			o.waiting = append(o.waiting, key)
		}
		return ok, err
	}
	// Sealed rows are a prefix of the queue. Anything before the last sealed row keeps its number.
	first := 0
	for i, r := range queue {
		if r.sealed {
			first = i + 1
			// A sealed row is sent as it is whatever the answer: an error only leaves it uncounted.
			if ok, err := included(r); err == nil && !ok {
				out.InFlight++
			}
		}
	}
	if first == len(queue) {
		return out, nil
	}
	next, err := strconv.ParseUint(queue[first].seq, 10, 64)
	if err != nil {
		return Revoked{}, err
	}
	for _, r := range queue[first:] {
		ok, err := included(r)
		if err != nil {
			return Revoked{}, err
		}
		if !ok {
			for _, q := range []string{"DELETE FROM alert_candidates WHERE phone=? AND seq=?", "DELETE FROM deliveries WHERE phone=? AND seq=?"} {
				if err = o.write(tx, q, phone, r.seq); err != nil {
					return Revoked{}, err
				}
			}
			out.Removed++
			if r.origin == "" {
				out.NoOrigin++
			}
			if expired[[2]string{r.conversation, r.origin}] {
				out.Unanswered++
				o.dropped = append(o.dropped, r.conversation)
			}
			continue
		}
		// Ascending, so the lower number is always free by the time it is taken.
		if to := sequence(next); to != r.seq {
			for _, q := range []string{"UPDATE deliveries SET seq=? WHERE phone=? AND seq=?", "UPDATE alert_candidates SET seq=? WHERE phone=? AND seq=?"} {
				if err = o.write(tx, q, to, phone, r.seq); err != nil {
					return Revoked{}, err
				}
			}
		}
		next++
	}
	if out.Removed > 0 {
		if err = o.write(tx, "UPDATE phones SET high=? WHERE phone=?", sequence(next-1), phone); err != nil {
			return Revoked{}, err
		}
	}
	return out, nil
}
