package mailbox

import (
	"os"
	"path/filepath"
)

func (o *Outbox) exists() bool {
	if o.db != nil {
		return true
	}
	_, err := os.Lstat(filepath.Join(o.dir, "outbox.sqlite"))
	return !os.IsNotExist(err)
}

// Backlog counts pending envelopes; a status check never creates an outbox.
func (o *Outbox) Backlog() (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.exists() {
		return 0, nil
	}
	if err := o.open(); err != nil {
		return 0, err
	}
	var n int64
	err := o.db.QueryRow("SELECT COUNT(*) FROM deliveries").Scan(&n)
	return n, err
}
