package mailbox

import (
	"database/sql"
	"time"
)

func (o *Outbox) CollectErrors() (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return 0, nil
	}
	if err := o.open(); err != nil {
		return 0, err
	}
	var n int
	err := o.db.QueryRow("SELECT COUNT(*) FROM collect_errors").Scan(&n)
	return n, err
}

// CollectReady limits repeated failed reads without retaining exception text.
func (o *Outbox) CollectReady(source string, now time.Time) (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return false, err
	}
	var at string
	err := o.db.QueryRow("SELECT after FROM collect_retry WHERE source=?", source).Scan(&at)
	if err == sql.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	after, err := time.Parse(time.RFC3339Nano, at)
	return !now.Before(after), err
}

func (o *Outbox) CollectAttempt(source string, now time.Time, failed bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.open(); err != nil {
		return err
	}
	if !failed {
		var n int
		if err := o.db.QueryRow("SELECT COUNT(*) FROM collect_errors WHERE source=?", source).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
	tx, err := o.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if failed {
		var attempts int
		err = tx.QueryRow("SELECT attempts FROM collect_failures WHERE source=?", source).Scan(&attempts)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		attempts = min(attempts+1, 7)
		delay := min(time.Minute*time.Duration(1<<uint(attempts-1)), time.Hour)
		if err = o.write(tx, "INSERT OR REPLACE INTO collect_failures VALUES(?,?)", source, attempts); err != nil {
			return err
		}
		if err = o.write(tx, "INSERT OR IGNORE INTO collect_errors VALUES(?)", source); err == nil {
			err = o.write(tx, "INSERT OR REPLACE INTO collect_retry VALUES(?,?)", source, now.Add(delay).UTC().Format(time.RFC3339Nano))
		}
	} else {
		if err = o.write(tx, "DELETE FROM collect_failures WHERE source=?", source); err != nil {
			return err
		}
		if err = o.write(tx, "DELETE FROM collect_errors WHERE source=?", source); err == nil {
			err = o.write(tx, "DELETE FROM collect_retry WHERE source=?", source)
		}
	}
	if err != nil {
		return err
	}
	return o.commit(tx)
}

// Prune collector metadata for sources outside discovery. Pending deliveries
// and the outbox stable-ID history remain independent of collector retention.
func (o *Outbox) CollectPruneErrors(sources []string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return nil
	}
	if err := o.open(); err != nil {
		return err
	}
	active := make(map[string]bool, len(sources))
	for _, source := range sources {
		active[source] = true
	}
	rows, err := o.db.Query("SELECT source FROM collect_state UNION SELECT source FROM collect_errors UNION SELECT source FROM collect_retry UNION SELECT source FROM collect_failures")
	if err != nil {
		return err
	}
	var stale []string
	for rows.Next() {
		var source string
		if err = rows.Scan(&source); err != nil {
			rows.Close()
			return err
		}
		if !active[source] {
			stale = append(stale, source)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(stale) == 0 {
		return err
	}
	tx, err := o.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, source := range stale {
		for _, table := range []string{"collect_errors", "collect_retry", "collect_failures", "collect_state", "collect_sources"} {
			if err = o.write(tx, "DELETE FROM "+table+" WHERE source=?", source); err != nil {
				return err
			}
		}
	}
	for _, table := range []string{"collect_seen", "collect_times"} {
		if err = o.write(tx, "DELETE FROM "+table+" WHERE conversation NOT IN (SELECT conversation FROM collect_sources)"); err != nil {
			return err
		}
	}
	return o.commit(tx)
}
