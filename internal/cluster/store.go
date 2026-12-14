// Package cluster persists membership and scheduled assignments on one coordinator.
package cluster

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ *sql.DB }

var ErrDenied = errors.New("membership or assignment refused")
var ErrOwned = errors.New("machine has an unresolved assignment")
var Label = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ -]{0,62}$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

func Secret() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
func Fingerprint(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "coordinator.db")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	db, err := openDatabase(path)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`
 CREATE TABLE IF NOT EXISTS invitations (hash TEXT PRIMARY KEY, expires INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS machines (id TEXT PRIMARY KEY, name TEXT NOT NULL, state TEXT NOT NULL, last_seen INTEGER NOT NULL DEFAULT 0, version TEXT NOT NULL DEFAULT '', available INTEGER, projects TEXT NOT NULL DEFAULT '[]');
 CREATE TABLE IF NOT EXISTS health (worker TEXT PRIMARY KEY, snapshot TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS tasks (id TEXT PRIMARY KEY, job TEXT NOT NULL, slot INTEGER NOT NULL, definition TEXT NOT NULL, head TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'queued', worker TEXT NOT NULL DEFAULT '', attempt INTEGER NOT NULL DEFAULT 0, result TEXT, UNIQUE(job,slot));
 CREATE UNIQUE INDEX IF NOT EXISTS task_worker ON tasks(worker) WHERE state='assigned';
 CREATE UNIQUE INDEX IF NOT EXISTS task_job ON tasks(job) WHERE state='assigned';
 CREATE TABLE IF NOT EXISTS cursors (job TEXT PRIMARY KEY, slot INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS indexed_usage (source TEXT PRIMARY KEY,worker TEXT NOT NULL,seq INTEGER NOT NULL,lines TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS usage (worker TEXT NOT NULL,source TEXT NOT NULL,generation INTEGER NOT NULL, data TEXT NOT NULL,PRIMARY KEY(worker,source));`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

// Opening an enrolled coordinator must never silently recreate a lost slot
// ledger. The SQLite open mode enforces this even if the file is removed
// between the membership check and opening the database.
func openDatabase(path string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=rw&_pragma=busy_timeout%285000%29"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}
func OpenExisting(dir string) (*Store, error) {
	db, err := openDatabase(filepath.Join(dir, "coordinator.db"))
	if err != nil {
		return nil, err
	}
	var tables int
	err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('invitations','machines','tasks','cursors','usage','indexed_usage','health')").Scan(&tables)
	if err != nil || tables != 7 {
		db.Close()
		return nil, errors.New("coordinator database is missing or incomplete; restore its durable state")
	}
	return &Store{db}, nil
}

type Invitation struct {
	Invitation string    `json:"invitation"`
	Expires    time.Time `json:"expires"`
}

func (s *Store) Invite(now time.Time) (Invitation, error) {
	key, err := Secret()
	if err != nil {
		return Invitation{}, err
	}
	exp := now.Add(10 * time.Minute)
	_, err = s.Exec("DELETE FROM invitations WHERE expires<=?", now.Unix())
	if err == nil {
		_, err = s.Exec("INSERT INTO invitations VALUES (?,?)", Fingerprint(key), exp.Unix())
	}
	return Invitation{key, exp}, err
}
func changed(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrDenied
	}
	return err
}
func (s *Store) Enroll(invitation, token, name string, now time.Time) error {
	if !digest.MatchString(token) || !digest.MatchString(invitation) || !Label.MatchString(name) {
		return ErrDenied
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var existing string
	err = tx.QueryRow("SELECT name FROM machines WHERE id=? AND state<>'removed'", Fingerprint(token)).Scan(&existing)
	if err == nil {
		if existing == name {
			return nil
		}
		return ErrDenied
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = changed(tx.Exec("DELETE FROM invitations WHERE hash=? AND expires>?", Fingerprint(invitation), now.Unix())); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO machines(id,name,state) VALUES(?,?,'pending')", Fingerprint(token), name)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Action(id, action, fingerprint string) error {
	if !digest.MatchString(id) {
		return ErrDenied
	}
	switch action {
	case "approve":
		if fingerprint != id {
			return ErrDenied
		}
		return changed(s.Exec("UPDATE machines SET state='ready' WHERE id=? AND state='pending'", id))
	case "pause", "drain", "resume":
		next := map[string]string{"pause": "paused", "drain": "draining", "resume": "ready"}[action]
		return changed(s.Exec("UPDATE machines SET state=? WHERE id=? AND state IN ('ready','paused','draining')", next, id))
	case "remove":
		// Retain the revoked fingerprint and its assignment/usage history.
		result, err := s.Exec("UPDATE machines SET state='removed' WHERE id=? AND state<>'removed' AND NOT EXISTS(SELECT 1 FROM tasks WHERE worker=? AND state IN ('assigned','reserved'))", id, id)
		if err = changed(result, err); errors.Is(err, ErrDenied) {
			return ErrOwned
		}
		return err
	}
	return ErrDenied
}

// Health contains no user-controlled text, project paths or account identifiers.
type Health struct {
	Live            int        `json:"live"`
	Paused          int        `json:"paused"`
	CleanupFailures *int       `json:"cleanup_failures,omitempty"`
	Browser         string     `json:"browser,omitempty"`
	BrowserAt       *time.Time `json:"browser_at,omitempty"`
}

func (s *Store) RecordHealth(id string, h *Health) error {
	if h == nil {
		_, err := s.Exec("DELETE FROM health WHERE worker=?", id)
		return err
	}
	if h.Live < 0 || h.Paused < 0 || h.Paused > h.Live || (h.CleanupFailures != nil && *h.CleanupFailures < 0) || (h.Browser != "" && h.Browser != "ready" && h.Browser != "unavailable") {
		return ErrDenied
	}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return changed(s.Exec("INSERT OR REPLACE INTO health SELECT id,? FROM machines WHERE id=? AND state IN ('ready','paused','draining')", string(b), id))
}

type Machine struct {
	Health         *Health    `json:"health,omitempty"`
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	State          string     `json:"state"`
	LastSeen       *time.Time `json:"lastSeen,omitempty"`
	Online         bool       `json:"online"`
	AvailableBytes *int64     `json:"availableBytes,omitempty"`
	Active         int        `json:"active"`
	Projects       []string   `json:"projects"`
	Version        string     `json:"version"`
}

func (s *Store) Machines(now time.Time) ([]Machine, error) {
	rows, err := s.Query("SELECT id,name,state,last_seen,available,version,projects,(SELECT snapshot FROM health WHERE worker=machines.id),(SELECT count(*) FROM tasks WHERE machines.id=worker AND tasks.state='assigned') FROM machines WHERE state<>'removed' ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Machine{}
	for rows.Next() {
		var m Machine
		var seen int64
		var projects string
		var snapshot sql.NullString
		if err := rows.Scan(&m.ID, &m.Name, &m.State, &seen, &m.AvailableBytes, &m.Version, &projects, &snapshot, &m.Active); err != nil {
			return nil, err
		}
		if snapshot.Valid {
			if err := json.Unmarshal([]byte(snapshot.String), &m.Health); err != nil {
				return nil, err
			}
		}
		if seen > 0 {
			at := time.Unix(seen, 0).UTC()
			m.LastSeen = &at
			m.Online = !now.After(at.Add(time.Minute))
		}
		if err := json.Unmarshal([]byte(projects), &m.Projects); err != nil {
			return nil, err
		}
		list = append(list, m)
	}
	return list, rows.Err()
}

type Spec struct {
	Job        string `json:"job"`
	Definition string `json:"definition"`
	Head       string `json:"head"`
}
type Task struct {
	Delivery string `json:"delivery,omitempty"`
	ID       string `json:"id"`
	Spec
	Slot    time.Time `json:"slot"`
	State   string    `json:"state"`
	Worker  string    `json:"worker,omitempty"`
	Attempt int       `json:"attempt"`
}

func TaskID(job string, slot time.Time) string {
	return Fingerprint(fmt.Sprintf("%s\x00%d", job, slot.Unix()))
}
func (s *Store) Schedule(spec Spec, slot time.Time, state string) error {
	_, err := s.Exec("INSERT INTO tasks(id,job,slot,definition,head,state) VALUES(?,?,?,?,?,?) ON CONFLICT(job,slot) DO NOTHING", TaskID(spec.Job, slot), spec.Job, slot.Unix(), spec.Definition, spec.Head, state)
	return err
}
func (s *Store) Cursor(job string) (time.Time, error) {
	var n int64
	err := s.QueryRow("SELECT slot FROM cursors WHERE job=?", job).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return time.Unix(n, 0).UTC(), err
}
func (s *Store) Advance(job string, t time.Time) error {
	_, err := s.Exec("INSERT INTO cursors VALUES(?,?) ON CONFLICT(job) DO UPDATE SET slot=max(slot,excluded.slot)", job, t.Unix())
	return err
}

const taskCols = "id,job,slot,definition,head,state,worker,attempt,coalesce(json_extract(result,'$.delivery'),'')"

type scanner interface{ Scan(...any) error }

func scanTask(row scanner) (Task, error) {
	var t Task
	var n int64
	err := row.Scan(&t.ID, &t.Job, &n, &t.Definition, &t.Head, &t.State, &t.Worker, &t.Attempt, &t.Delivery)
	t.Slot = time.Unix(n, 0).UTC()
	return t, err
}
func (s *Store) Tasks() ([]Task, error) {
	rows, err := s.Query("SELECT " + taskCols + " FROM tasks ORDER BY (state='assigned') DESC,slot DESC,id LIMIT 200")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// Claim only an exact intersection of coordinator and worker approvals. A lost
// reply returns the existing assignment. Contact loss never releases ownership.
func (s *Store) Poll(id, version string, available *int64, projects []string, eligible []Spec, now time.Time) (*Task, error) {
	tx, err := s.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	data, err := json.Marshal(projects)
	if err != nil {
		return nil, err
	}
	if err = changed(tx.Exec("UPDATE machines SET version=?,available=?,projects=?,last_seen=? WHERE id=? AND state IN ('ready','paused','draining')", version, available, string(data), now.Unix(), id)); err != nil {
		return nil, err
	}
	current, err := scanTask(tx.QueryRow("SELECT "+taskCols+" FROM tasks WHERE worker=? AND state='assigned'", id))
	if err == nil {
		return &current, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	for _, e := range eligible {
		// Capacity one per worker and per logical job. Even if overlapping polls
		// come through separate processes, the unique indexes enforce both limits.
		task, err := scanTask(tx.QueryRow("UPDATE tasks SET worker=?,attempt=attempt+1,state='assigned' WHERE id=(SELECT id FROM tasks WHERE job=? AND definition=? AND head=? AND ((state='reserved' AND worker=?) OR (state='queued' AND slot<=?)) ORDER BY slot DESC LIMIT 1) AND EXISTS(SELECT 1 FROM machines WHERE id=? AND state='ready') AND NOT EXISTS(SELECT 1 FROM tasks WHERE job=? AND state='assigned') RETURNING "+taskCols, id, e.Job, e.Definition, e.Head, id, now.Unix(), id, e.Job))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &task, tx.Commit()
	}
	return nil, tx.Commit()
}

type Result struct {
	ID       string `json:"id"`
	Attempt  int    `json:"attempt"`
	State    string `json:"state"`
	Delivery string `json:"delivery,omitempty"`
}

// A receipt is immutable. A retry after the response is lost succeeds only if
// it is byte-for-byte equivalent to the first accepted outcome.
type receiptDB interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}

func (s *Store) FinishReceipt(id string, r Result, g Generation) error {
	if r.ID != g.Source {
		return ErrDenied
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = finishResult(tx, id, r); err != nil {
		return err
	}
	if err = ingestGeneration(tx, id, g); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Finish(id string, r Result) error { return finishResult(s, id, r) }
func finishResult(s receiptDB, id string, r Result) error {
	switch r.State {
	case "succeeded", "failed", "missed", "stopped", "timed-out", "unknown":
	default:
		return ErrDenied
	}
	switch r.Delivery {
	case "", "delivered", "failed", "skipped", "partial", "unknown":
	default:
		return ErrDenied
	}
	data, _ := json.Marshal(r)
	return changed(s.Exec("UPDATE tasks SET state=?,result=? WHERE id=? AND worker=? AND attempt=? AND (state='assigned' OR result=?) AND EXISTS(SELECT 1 FROM machines WHERE id=? AND state IN ('ready','paused','draining'))", r.State, string(data), r.ID, id, r.Attempt, string(data), id))
}
func (s *Store) Pending() ([]Task, error) {
	rows, err := s.Query("SELECT " + taskCols + " FROM tasks WHERE state='queued' ORDER BY slot")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}
func (s *Store) Miss(id string) error {
	_, err := s.Exec("UPDATE tasks SET state='missed' WHERE id=? AND state='queued'", id)
	return err
}
func (s *Store) Authorized(id string) bool {
	var found bool
	return s.QueryRow("SELECT EXISTS(SELECT 1 FROM machines WHERE id=? AND state IN ('ready','paused','draining'))", id).Scan(&found) == nil && found
}

type Tokens struct {
	Input      int64 `json:"input"`
	CacheRead  int64 `json:"cacheRead"`
	CacheWrite int64 `json:"cacheWrite"`
	Output     int64 `json:"output"`
}
type Generation struct {
	Source     string  `json:"source"`
	Generation int64   `json:"generation"`
	Tokens     *Tokens `json:"tokens"`
}
type UsageSummary struct {
	Worker  string `json:"worker"`
	Runs    int    `json:"runs"`
	Missing int    `json:"missing"`
	Tokens  Tokens `json:"tokens"`
}

func (s *Store) Ingest(worker string, g Generation) error { return ingestGeneration(s, worker, g) }
func ingestGeneration(s receiptDB, worker string, g Generation) error {
	if !digest.MatchString(g.Source) || g.Generation < 1 {
		return ErrDenied
	}
	if t := g.Tokens; t != nil {
		for _, n := range []int64{t.Input, t.Output, t.CacheWrite, t.CacheRead} {
			if n < 0 || n > 1e15 {
				return ErrDenied
			}
		}
	}
	data, _ := json.Marshal(g.Tokens)
	_, err := s.Exec(`INSERT INTO usage(worker,source,generation,data) SELECT ?,?,?,? WHERE EXISTS (SELECT 1 FROM tasks WHERE id=? AND worker=?) AND EXISTS (SELECT 1 FROM machines WHERE id=? AND state IN ('ready','paused','draining'))
 ON CONFLICT(worker,source) DO UPDATE SET generation=excluded.generation,data=excluded.data WHERE usage.generation<excluded.generation`, worker, g.Source, g.Generation, string(data), g.Source, worker, worker)
	if err != nil {
		return err
	}
	var generation int64
	var saved string
	if err = s.QueryRow("SELECT generation,data FROM usage WHERE worker=? AND source=?", worker, g.Source).Scan(&generation, &saved); err != nil {
		return ErrDenied
	}
	if generation == g.Generation && saved != string(data) {
		return ErrDenied
	}
	return nil
}
func (s *Store) Usage() ([]UsageSummary, error) {
	rows, err := s.Query(`SELECT worker,count(*),sum(data='null'),coalesce(sum(json_extract(data,'$.input')),0),coalesce(sum(json_extract(data,'$.cacheRead')),0),coalesce(sum(json_extract(data,'$.cacheWrite')),0),coalesce(sum(json_extract(data,'$.output')),0) FROM usage GROUP BY worker ORDER BY worker`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageSummary{}
	for rows.Next() {
		var u UsageSummary
		if err := rows.Scan(&u.Worker, &u.Runs, &u.Missing, &u.Tokens.Input, &u.Tokens.CacheRead, &u.Tokens.CacheWrite, &u.Tokens.Output); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Skip missed slots while a previously scheduled definition is paused,
// unapproved, removed or no longer points to the registered branch.
func (s *Store) SkipInactive(active []string, now time.Time) error {
	if active == nil {
		active = []string{}
	}
	names, err := json.Marshal(active)
	if err != nil {
		return err
	}
	_, err = s.Exec("UPDATE cursors SET slot=? WHERE slot<? AND job NOT IN (SELECT value FROM json_each(?))", now.Unix(), now.Unix(), string(names))
	return err
}

// RestoreReceipt is a coordinator-local operator action after a backup restore.
// It cannot replace a different claim, reopen work, or trigger publication.
func (s *Store) RestoreReceipt(t Task, r Result, g Generation) error {
	if !digest.MatchString(t.Worker) || t.Job == "" || t.ID != TaskID(t.Job, t.Slot) || t.ID != r.ID || t.ID != g.Source || t.State != "assigned" || t.Attempt != 1 || r.Attempt != t.Attempt || !s.Authorized(t.Worker) {
		return ErrDenied
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec("INSERT INTO tasks(id,job,slot,definition,head,state,worker,attempt) VALUES(?,?,?,?,?,'assigned',?,?) ON CONFLICT(id) DO NOTHING", t.ID, t.Job, t.Slot.Unix(), t.Definition, t.Head, t.Worker, t.Attempt)
	if err != nil {
		return err
	}
	var matches bool
	if err = tx.QueryRow("SELECT job=? AND slot=? AND definition=? AND head=? FROM tasks WHERE id=?", t.Job, t.Slot.Unix(), t.Definition, t.Head, t.ID).Scan(&matches); err != nil || !matches {
		return ErrDenied
	}
	_, err = tx.Exec("UPDATE tasks SET state='assigned',worker=?,attempt=? WHERE id=? AND attempt=0 AND ((state='queued' AND worker='') OR (state='reserved' AND worker=?))", t.Worker, t.Attempt, t.ID, t.Worker)
	if err != nil {
		return err
	}
	if err = finishResult(tx, t.Worker, r); err != nil {
		return err
	}
	if err = ingestGeneration(tx, t.Worker, g); err != nil {
		return err
	}
	return tx.Commit()
}
