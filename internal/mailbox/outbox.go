package mailbox

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Outbox retains plaintext and per-phone envelopes only in the private relay
// state folder. Construction is lazy: a disabled delivery never creates a store.
// Callers must pass authenticated capability and opt-in state to Queue.
type Outbox struct {
	mu  sync.Mutex
	dir string
	db  *sql.DB
	// Included decides, at the moment it is asked, whether a delivery may go to the phone, from
	// its conversation and the origin its message was queued with (Message.Origin, which this
	// package never interprets). It is asked by Revoke and again inside the transaction that
	// seals a delivery (outbox_revoke.go). nil includes every delivery.
	Included func(conversation, origin string) (bool, error)
	// Now is the clock, time.Now when nil; Unanswered is told of each delivery removed because
	// Included could not answer for it for UnansweredFor (outbox_revoke.go).
	Now        func() time.Time
	Unanswered func(conversation string)
	// Tests stop the process after each SQL write, including commit.
	afterWrite func()
	waiting    [][2]string // asked in this pass and not answered: their first time is recorded
	answered   [][2]string // answered in this pass after not being: their record is cleared
	dropped    []string    // removed in this pass as unanswerable, for Unanswered once it is committed
}

func NewOutbox(relayState string) *Outbox { return &Outbox{dir: relayState} }

// outboxSync is SQLite's synchronous setting. Only a test that replays a day of traffic, and does
// not test durability, turns it off; every other caller waits for the disk.
var outboxSync = "FULL"

func (o *Outbox) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.db == nil {
		return nil
	}
	err := o.db.Close()
	o.db = nil
	return err
}

const outboxSchema = `
CREATE TABLE IF NOT EXISTS alert_candidates (phone TEXT, seq TEXT, conversation TEXT, accepted INTEGER, ready INTEGER, PRIMARY KEY(phone,seq));
CREATE TABLE IF NOT EXISTS alert_pending (phone TEXT, conversation TEXT, PRIMARY KEY(phone,conversation));
CREATE TABLE IF NOT EXISTS alert_recent (phone TEXT, conversation TEXT, at INTEGER);
CREATE TABLE IF NOT EXISTS push_status (phone TEXT PRIMARY KEY, status TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS alert_days (phone TEXT, day TEXT, count INTEGER, PRIMARY KEY(phone,day));
CREATE TABLE IF NOT EXISTS collect_sources (source TEXT PRIMARY KEY, conversation TEXT);
CREATE TABLE IF NOT EXISTS collect_state (source TEXT PRIMARY KEY, state BLOB);
CREATE TABLE IF NOT EXISTS collect_times (conversation TEXT, id TEXT, kind TEXT, hash TEXT, at TEXT, PRIMARY KEY(conversation,id,kind,hash));
CREATE INDEX IF NOT EXISTS collect_times_text ON collect_times(conversation,kind,hash);
CREATE TABLE IF NOT EXISTS collect_seen (conversation TEXT, fingerprint TEXT, PRIMARY KEY(conversation,fingerprint));
CREATE TABLE IF NOT EXISTS collect_errors (source TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS collect_failures (source TEXT PRIMARY KEY, attempts INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS collect_retry (source TEXT PRIMARY KEY, after TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS send_errors (phone TEXT PRIMARY KEY, error TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS undecided (conversation TEXT, origin TEXT, since INTEGER NOT NULL, PRIMARY KEY(conversation,origin));
CREATE TABLE IF NOT EXISTS phones (phone TEXT PRIMARY KEY, high TEXT NOT NULL, accepted TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS messages (
 conversation TEXT, id TEXT, rev INTEGER, hash BLOB NOT NULL,
 PRIMARY KEY(conversation,id,rev));
CREATE TABLE IF NOT EXISTS deliveries (
 phone TEXT, seq TEXT, conversation TEXT, id TEXT, rev INTEGER,
 body BLOB NOT NULL, cipher BLOB, binding BLOB, origin TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(phone,seq),
 FOREIGN KEY(phone) REFERENCES phones(phone),
 FOREIGN KEY(conversation,id,rev) REFERENCES messages(conversation,id,rev));`

func (o *Outbox) open() error {
	if o.db != nil {
		return nil
	}
	if err := privateOutboxPath(o.dir, true); err != nil {
		return err
	}
	if err := os.MkdirAll(o.dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(o.dir, 0700); err != nil {
		return err
	}
	// Persist a newly created relay folder's entry as well as the database entry.
	parent, err := os.Open(filepath.Dir(o.dir))
	if err != nil {
		return err
	}
	err = parent.Sync()
	parent.Close()
	if err != nil {
		return err
	}
	path := filepath.Join(o.dir, "outbox.sqlite")
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if err := privateOutboxPath(path+suffix, false); err != nil {
			return err
		}
	}
	// Precreate so SQLite's journal inherits 0600 even under a permissive umask.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String()+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous("+outboxSync+")&_pragma=journal_mode(DELETE)&_pragma=temp_store(MEMORY)&_pragma=secure_delete(ON)&_txlock=immediate")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(outboxSchema); err != nil {
		db.Close()
		return err
	}
	// A store made before deliveries carried an origin gets the column; its rows have none.
	var has int
	if err = db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('deliveries') WHERE name='origin'").Scan(&has); err == nil && has == 0 {
		_, err = db.Exec("ALTER TABLE deliveries ADD COLUMN origin TEXT NOT NULL DEFAULT ''")
	}
	if err != nil {
		db.Close()
		return err
	}
	// Persist the directory entry before returning a successful queue commit.
	d, err := os.Open(o.dir)
	if err == nil {
		err = d.Sync()
		d.Close()
	}
	if err != nil {
		db.Close()
		return err
	}
	o.db = db
	return nil
}

func (o *Outbox) write(tx *sql.Tx, query string, args ...any) error {
	if _, err := tx.Exec(query, args...); err != nil {
		return err
	}
	if o.afterWrite != nil {
		o.afterWrite()
	}
	return nil
}
func (o *Outbox) commit(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	if o.afterWrite != nil {
		o.afterWrite()
	}
	return nil
}

func sequence(n uint64) string { return fmt.Sprintf("%020d", n) }

var ErrOutboxConflict = errors.New("mailbox: conflicting saved revision")
var ErrOutboxOrder = errors.New("mailbox: acceptance must match the first sealed envelope")

// Refuse aliases to stores outside the private relay folder. Parent directories
// are trusted state configuration; the final directory and database are not links.
func privateOutboxPath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return errors.New("mailbox: unsafe outbox path")
	}
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}
