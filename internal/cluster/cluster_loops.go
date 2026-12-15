package cluster

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// A reserved loop already has a destination and a branch, but consumes a worker
// slot only when that worker offers the exact approved manifest.
func IsLoop(job string) bool { return strings.HasPrefix(job, "loop:") }

func (s *Store) ReserveLoop(target string, spec Spec, now time.Time) (string, error) {
	if !digest.MatchString(target) || !digest.MatchString(spec.Definition) || !IsLoop(spec.Job) {
		return "", ErrDenied
	}
	tx, err := s.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Created on first use, including on coordinators enrolled before loops.
	if _, err = tx.Exec("CREATE UNIQUE INDEX IF NOT EXISTS loop_branch ON tasks(job) WHERE job LIKE 'loop:%' AND state IN ('assigned','reserved')"); err != nil {
		return "", err
	}
	var existing, hash, owner string
	err = tx.QueryRow("SELECT id,definition,worker FROM tasks WHERE job=? AND state IN ('assigned','reserved')", spec.Job).Scan(&existing, &hash, &owner)
	if err == nil {
		if hash != spec.Definition || owner != target {
			return "", ErrOwned
		}
		return existing, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	// Queue retries may arrive after an assignment has already completed.
	// A reservation cancelled before its first claim can be queued again.
	err = tx.QueryRow("SELECT id FROM tasks WHERE job=? AND definition=? AND worker=? AND attempt>0 ORDER BY slot DESC LIMIT 1", spec.Job, spec.Definition, target).Scan(&existing)
	if err == nil {
		return existing, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var sec int64
	if err = tx.QueryRow("SELECT max(?,coalesce(max(slot)+1,?)) FROM tasks WHERE job=?", now.Unix(), now.Unix(), spec.Job).Scan(&sec); err != nil {
		return "", err
	}
	slot := time.Unix(sec, 0)
	id := TaskID(spec.Job, slot)
	if err = changed(tx.Exec("INSERT INTO tasks(id,job,slot,definition,head,state,worker) SELECT ?,?,?,?,?,'reserved',id FROM machines WHERE id=? AND state='ready'", id, spec.Job, slot.Unix(), spec.Definition, spec.Head, target)); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

func (s *Store) CancelLoop(id string) error {
	return changed(s.Exec("UPDATE tasks SET state='stopped' WHERE id=? AND job LIKE 'loop:%' AND state='reserved'", id))
}
