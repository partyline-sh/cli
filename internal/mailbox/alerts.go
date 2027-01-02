package mailbox

import "time"

// ClaimAlert consumes one conversation's accepted-message hints. Reservations
// are durable before HTTP: an ambiguous response or crash must not cause a flood.
// Failed sends count toward limits; there is deliberately no automatic retry.
func (o *Outbox) ClaimAlert(phone string, now time.Time, allowed func(string) bool) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return false, nil
	}
	if err := o.open(); err != nil {
		return false, err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT conversation FROM alert_pending WHERE phone=? ORDER BY conversation", phone)
	if err != nil {
		return false, err
	}
	var conversations []string
	for rows.Next() {
		var c string
		if err = rows.Scan(&c); err != nil {
			rows.Close()
			return false, err
		}
		conversations = append(conversations, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, c := range conversations {
		if !allowed(c) {
			if err = o.write(tx, "DELETE FROM alert_pending WHERE phone=? AND conversation=?", phone, c); err != nil {
				return false, err
			}
			continue
		}
		var count, recent int
		if err = tx.QueryRow("SELECT COUNT(*),COALESCE(SUM(CASE WHEN conversation=? AND at>? THEN 1 ELSE 0 END),0) FROM alert_recent WHERE phone=? AND at>?", c, now.Add(-time.Minute).UnixNano(), phone, now.Add(-time.Hour).UnixNano()).Scan(&count, &recent); err != nil {
			return false, err
		}
		if count >= 60 || recent > 0 {
			continue
		}
		if err = o.write(tx, "DELETE FROM alert_pending WHERE phone=? AND conversation=?", phone, c); err != nil {
			return false, err
		}
		if err = o.write(tx, "DELETE FROM alert_recent WHERE phone=? AND at<=?", phone, now.Add(-time.Hour).UnixNano()); err != nil {
			return false, err
		}
		if err = o.write(tx, "INSERT INTO alert_recent VALUES(?,?,?)", phone, c, now.UnixNano()); err != nil {
			return false, err
		}
		if err = o.write(tx, "INSERT INTO alert_days VALUES(?,?,1) ON CONFLICT(phone,day) DO UPDATE SET count=count+1", phone, now.UTC().Format("2006-01-02")); err != nil {
			return false, err
		}
		return true, o.commit(tx)
	}
	return false, o.commit(tx)
}

func (o *Outbox) AlertCount(phone string, now time.Time) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return 0, nil
	}
	if err := o.open(); err != nil {
		return 0, err
	}
	var n int
	err := o.db.QueryRow("SELECT COALESCE(SUM(count),0) FROM alert_days WHERE phone=? AND day=?", phone, now.UTC().Format("2006-01-02")).Scan(&n)
	return n, err
}
