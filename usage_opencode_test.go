package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opencodeFixture is an invented opencode store with the real one's message table.
type opencodeFixture struct {
	t  *testing.T
	db *sql.DB
}

func newOpencodeFixture(t *testing.T, home string) *opencodeFixture {
	t.Helper()
	path := opencodeDB(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return &opencodeFixture{t: t, db: db}
}

// assistant adds an assistant message created at the given local hour of 2026-03-02 (UTC-07:00).
func (o *opencodeFixture) assistant(id, session, model string, hour int, cost float64, in, out, reasoning, cacheRead, cacheWrite int, completed bool) {
	o.t.Helper()
	created := int64(1772434800000) + int64(hour)*3600_000 // 2026-03-02T00:00:00-07:00
	done := ""
	if completed {
		done = fmt.Sprintf(`,"completed":%d`, created+5000)
	}
	data := fmt.Sprintf(`{"role":"assistant","providerID":"acme","modelID":%q,"cost":%g,"tokens":{"total":%d,"input":%d,"output":%d,"reasoning":%d,"cache":{"read":%d,"write":%d}},"path":{"cwd":"/work/delta"},"time":{"created":%d%s}}`,
		model, cost, in+out+reasoning+cacheRead+cacheWrite, in, out, reasoning, cacheRead, cacheWrite, created, done)
	// time_updated is "now" for a message still being written, long ago for one left unfinished.
	updated := created
	if !completed && id == "msg-live" {
		updated = 4102444800000 // far in the future: always inside the settle time
	}
	if _, err := o.db.Exec(`INSERT INTO message (id, session_id, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?)`, id, session, created, updated, data); err != nil {
		o.t.Fatal(err)
	}
}

func TestUsageReadsOpencodeStore(t *testing.T) {
	engineOf := func(rep usageReport, name string) usageEngine {
		for _, e := range rep.Engines {
			if e.Engine == name {
				return e
			}
		}
		return usageEngine{}
	}

	t.Run("totals by model, the position, and a message still being written", func(t *testing.T) {
		f := newUsageFixture(t)
		o := newOpencodeFixture(t, f.home)
		if _, err := o.db.Exec(`INSERT INTO message VALUES ('msg-u1', 'oc-1', 1772434800000, 1772434800000, '{"role":"user","time":{"created":1772434800000}}')`); err != nil {
			t.Fatal(err)
		}
		o.assistant("msg-1", "oc-1", "secure-large", 9, 0.5, 100, 20, 5, 300, 40, true)
		o.assistant("msg-2", "oc-1", "secure-small", 10, 0.25, 10, 2, 0, 30, 4, true)
		o.assistant("msg-3", "oc-2", "secure-large", 11, 0, 1, 1, 1, 1, 1, true)
		models := f.rows("model")
		// Reasoning is output: {input, cache write, cache read, output + reasoning}.
		if models["acme/secure-large"] != (usageTokens{101, 41, 301, 27}) || models["acme/secure-small"] != (usageTokens{10, 4, 30, 2}) || len(models) != 2 {
			t.Errorf("models = %v", models)
		}
		rep := f.report("session", 7)
		if e := engineOf(rep, "opencode"); e.Status != usageReported || e.Reason != "" || e.Tokens == nil || *e.Tokens != (usageTokens{111, 45, 331, 29}) {
			t.Errorf("engine = %+v", e)
		}
		if len(rep.Rows) != 2 || rep.Rows[0].Key != "oc-1" || rep.Rows[0].Folder != "/work/delta" || rep.Rows[0].Engine != "opencode" {
			t.Errorf("rows = %+v", rep.Rows)
		}
		var reported float64
		var position int64
		_ = withUsageIndex(func(ix *usageIndex, rows []usageRow) ([]usageRow, error) {
			for _, r := range rows {
				reported += r.Reported
			}
			position = ix.Sources[opencodeDB(f.home)].Offset
			return nil, nil
		})
		if reported != 0.75 || position != 4 {
			t.Errorf("reported cost = %v, position = %d; want 0.75 and rowid 4", reported, position)
		}

		// Only what is after the position is read; a message still streaming waits, and so does what follows it.
		o.assistant("msg-4", "oc-2", "secure-small", 12, 0, 1000, 0, 0, 0, 0, true)
		o.assistant("msg-live", "oc-2", "secure-small", 13, 0, 7, 7, 0, 0, 0, false)
		o.assistant("msg-6", "oc-2", "secure-small", 14, 0, 2000, 0, 0, 0, 0, true)
		if got := f.rows("model")["acme/secure-small"]; got != (usageTokens{1010, 4, 30, 2}) {
			t.Errorf("after an append with a streaming message: %+v", got)
		}
		if _, err := o.db.Exec(`UPDATE message SET data = json_set(data, '$.time.completed', 1, '$.tokens.output', 70) WHERE id = 'msg-live'`); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if got := f.rows("model")["acme/secure-small"]; got != (usageTokens{3017, 4, 30, 72}) {
				t.Errorf("after the message completed: %+v", got)
			}
		}
	})

	t.Run("a missing store is not reported, with the reason", func(t *testing.T) {
		f := newUsageFixture(t)
		rep := f.report("day", 7)
		if e := engineOf(rep, "opencode"); e.Status != "not reported" || e.Reason != "no store found" || e.Tokens != nil {
			t.Errorf("engine = %+v", e)
		}
	})

	t.Run("a locked store is not reported, with the reason, and the command still answers", func(t *testing.T) {
		f := newUsageFixture(t)
		f.seed()
		o := newOpencodeFixture(t, f.home)
		o.assistant("msg-1", "oc-1", "secure-large", 9, 0, 100, 20, 0, 0, 0, true)
		conn, err := o.db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
			t.Fatal(err)
		}
		rep := f.report("day", 7)
		e := engineOf(rep, "opencode")
		if e.Status != "not reported" || !strings.Contains(e.Reason, "locked") || e.Tokens != nil {
			t.Errorf("engine = %+v", e)
		}
		if rep.Total != (usageTokens{1211, 22, 908, 151}) {
			t.Errorf("the other engines' total = %+v", rep.Total)
		}
		var text strings.Builder
		usagePrint(&text, rep)
		if !strings.Contains(text.String(), "opencode     not reported (") {
			t.Errorf("text:\n%s", text.String())
		}
		// Unlocked, it is read; locked again later, the figures stay and the reason is given.
		if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
			t.Fatal(err)
		}
		if e := engineOf(f.report("day", 7), "opencode"); e.Status != usageReported || *e.Tokens != (usageTokens{100, 0, 0, 20}) {
			t.Errorf("after unlock: %+v", e)
		}
		if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
			t.Fatal(err)
		}
		if e := engineOf(f.report("day", 7), "opencode"); e.Status != usageReported || *e.Tokens != (usageTokens{100, 0, 0, 20}) || !strings.Contains(e.Reason, "locked") {
			t.Errorf("locked after a read: %+v", e)
		}
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		conn.Close()
	})
}
