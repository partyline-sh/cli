package mailbox

import (
	"database/sql"
	"errors"

	"github.com/flynn/noise"
)

// Batch saves at most ten envelopes (under the API's 512 KiB JSON limit).
// None are accepted locally until the complete upload succeeds.
func (o *Outbox) Batch(machine, phone string, local noise.DHKey, public []byte) ([]Envelope, error) {
	var batch []Envelope
	var after uint64
	for len(batch) < 10 {
		e, err := o.nextAfter(machine, phone, local, public, after)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, err
		}
		batch = append(batch, e)
		after = e.Sequence
	}
	return batch, nil
}

func (o *Outbox) RemovePhone(phone string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return nil
	}
	if err := o.open(); err != nil {
		return err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{"DELETE FROM deliveries WHERE phone=?", "DELETE FROM phones WHERE phone=?", "DELETE FROM send_errors WHERE phone=?", "DELETE FROM alert_candidates WHERE phone=?", "DELETE FROM alert_pending WHERE phone=?", "DELETE FROM alert_recent WHERE phone=?", "DELETE FROM alert_days WHERE phone=?", "DELETE FROM push_status WHERE phone=?"} {
		if err = o.write(tx, q, phone); err != nil {
			return err
		}
	}
	return o.commit(tx)
}

type SendStatus struct {
	Phone   string
	Backlog int64
	Error   string
}

func (o *Outbox) SendStatuses() ([]SendStatus, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return nil, nil
	}
	if err := o.open(); err != nil {
		return nil, err
	}
	rows, err := o.db.Query(`SELECT p.phone,
 (SELECT COUNT(*) FROM deliveries d WHERE d.phone=p.phone),
 COALESCE(e.error,'') FROM
 (SELECT phone FROM phones UNION SELECT phone FROM send_errors) p
 LEFT JOIN send_errors e ON e.phone=p.phone ORDER BY p.phone`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var statuses []SendStatus
	for rows.Next() {
		var s SendStatus
		if err = rows.Scan(&s.Phone, &s.Backlog, &s.Error); err != nil {
			return nil, err
		}
		statuses = append(statuses, s)
	}
	return statuses, rows.Err()
}

// Only fixed failure markers are accepted, never a network error or response.
func (o *Outbox) SendError(phone string, failed bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !failed && !o.exists() {
		return nil
	}
	if err := o.open(); err != nil {
		return err
	}
	if !failed {
		_, err := o.db.Exec("DELETE FROM send_errors WHERE phone=?", phone)
		return err
	}
	_, err := o.db.Exec("INSERT OR REPLACE INTO send_errors VALUES(?,?)", phone, "upload needs retry")
	return err
}
