package mailbox

import (
	"database/sql"
	"fmt"
)

// PushResult stores only a numeric HTTP status, or a fixed transport marker.
// Never persist response bodies, URLs or the raw error (which can contain keys).
func (o *Outbox) PushResult(phone string, code int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return nil
	}
	if err := o.open(); err != nil {
		return err
	}
	status := "transport error"
	if code >= 100 && code <= 599 {
		status = fmt.Sprintf("HTTP %d", code)
	}
	// A phone removed while HTTP was in flight must not regain state.
	_, err := o.db.Exec("INSERT OR REPLACE INTO push_status SELECT phone,? FROM phones WHERE phone=?", status, phone)
	return err
}

func (o *Outbox) PushStatus(phone string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return "", nil
	}
	if err := o.open(); err != nil {
		return "", err
	}
	var status string
	err := o.db.QueryRow("SELECT status FROM push_status WHERE phone=?", phone).Scan(&status)
	if err == sql.ErrNoRows {
		err = nil
	}
	return status, err
}
