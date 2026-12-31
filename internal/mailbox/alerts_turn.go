package mailbox

// FinishTurn marks only the last queued agent row per phone for this conversation.
// Claude records the boundary separately from its reply. Acceptance and this
// marker can arrive in either order; neither emits an alert before acceptance.
func (o *Outbox) FinishTurn(conversation string) error {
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
	queries := []string{
		`DELETE FROM alert_candidates WHERE conversation=? AND (phone,seq) NOT IN
		 (SELECT phone,MAX(seq) FROM alert_candidates WHERE conversation=? GROUP BY phone)`,
		`UPDATE alert_candidates SET ready=1 WHERE conversation=?`,
		`INSERT OR IGNORE INTO alert_pending SELECT phone,conversation FROM alert_candidates WHERE conversation=? AND accepted=1`,
		`DELETE FROM alert_candidates WHERE conversation=? AND accepted=1`,
	}
	for i, q := range queries {
		args := []any{conversation}
		if i == 0 {
			args = append(args, conversation)
		}
		if err = o.write(tx, q, args...); err != nil {
			return err
		}
	}
	return o.commit(tx)
}
