package main

import (
	"fmt"
	"testing"
)

// upgrade adds opencode 2's tables to the fixture store, as its upgrade does: the old table stays.
func (o *opencodeFixture) upgrade(withSessions bool) {
	o.t.Helper()
	stmts := []string{`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL, seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`}
	if withSessions {
		stmts = append(stmts, `CREATE TABLE session_v2 (id text PRIMARY KEY, parent_id text, directory text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL)`)
	}
	for _, s := range stmts {
		if _, err := o.db.Exec(s); err != nil {
			o.t.Fatal(err)
		}
	}
}

func (o *opencodeFixture) session2(id, parent, directory string) {
	o.t.Helper()
	var p any
	if parent != "" {
		p = parent
	}
	if _, err := o.db.Exec(`INSERT INTO session_v2 (id, parent_id, directory, time_created, time_updated) VALUES (?, ?, ?, 0, 0)`, id, p, directory); err != nil {
		o.t.Fatal(err)
	}
}

// message2 adds a version 2 row of the given type at 09:00 local on 2026-03-02.
func (o *opencodeFixture) message2(id, session, kind, model string, cost float64, in, out, reasoning, cacheRead, cacheWrite int) {
	o.t.Helper()
	const created = int64(1772434800000) + 9*3600_000
	data := fmt.Sprintf(`{"time":{"created":%d}}`, created)
	if kind == "assistant" {
		data = fmt.Sprintf(`{"time":{"created":%d,"completed":%d},"agent":"build","model":{"id":%q,"providerID":"acme","variant":"high"},"cost":%g,"tokens":{"input":%d,"output":%d,"reasoning":%d,"cache":{"read":%d,"write":%d}}}`,
			created, created+5000, model, cost, in, out, reasoning, cacheRead, cacheWrite)
	}
	var seq int
	_ = o.db.QueryRow(`SELECT COUNT(*) FROM session_message`).Scan(&seq)
	if _, err := o.db.Exec(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES (?, ?, ?, ?, ?, ?, ?)`, id, session, kind, seq, created, created, data); err != nil {
		o.t.Fatal(err)
	}
}

// copyOld copies the old table's messages into the new one under the same ids, as the upgrade does.
func (o *opencodeFixture) copyOld() {
	o.t.Helper()
	if _, err := o.db.Exec(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data)
		SELECT id, session_id, json_extract(data, '$.role'), 1000 + rowid, time_created, time_updated,
		  json_set(data, '$.model', json_object('id', json_extract(data, '$.modelID'), 'providerID', json_extract(data, '$.providerID'))) FROM message`); err != nil {
		o.t.Fatal(err)
	}
}

func TestUsageReadsOpencode2Store(t *testing.T) {
	positions := func(f *usageFixture) (old, next int64) {
		_ = withUsageIndex(func(ix *usageIndex, _ []usageRow) ([]usageRow, error) {
			if src := ix.Sources[opencodeDB(f.home)]; src != nil {
				old, next = src.Offset, src.Offset2
			}
			return nil, nil
		})
		return
	}
	engine := func(rep usageReport) usageEngine {
		for _, e := range rep.Engines {
			if e.Engine == "opencode" {
				return e
			}
		}
		return usageEngine{}
	}

	t.Run("version 2 only, with a subagent session", func(t *testing.T) {
		f := newUsageFixture(t)
		o := newOpencodeFixture(t, f.home)
		if _, err := o.db.Exec(`DROP TABLE message`); err != nil {
			t.Fatal(err)
		}
		o.upgrade(true)
		o.session2("oc2-main", "", "/work/delta")
		o.session2("oc2-sub", "oc2-main", "/work/delta")
		for _, kind := range []string{"user", "system", "synthetic", "idle", "compaction", "model-switched"} {
			o.message2("m-"+kind, "oc2-main", kind, "", 0, 0, 0, 0, 0, 0)
		}
		o.message2("m-1", "oc2-main", "assistant", "secure-large", 0.5, 100, 20, 5, 300, 40)
		o.message2("m-2", "oc2-main", "assistant", "secure-small", 0, 10, 2, 0, 30, 4)
		o.message2("m-3", "oc2-sub", "assistant", "secure-small", 0.25, 1, 2, 3, 4, 5)
		for range 2 {
			models := f.rows("model")
			if len(models) != 2 || models["acme/secure-large"] != (usageTokens{100, 40, 300, 25}) || models["acme/secure-small"] != (usageTokens{11, 9, 34, 7}) {
				t.Errorf("models = %v", models)
			}
		}
		kinds := map[string]usageLine{}
		for _, l := range f.report("kind", 7).Rows {
			kinds[l.Key] = l
		}
		if kinds["interactive"].Tokens != (usageTokens{110, 44, 330, 27}) || kinds["subagent"].Tokens != (usageTokens{1, 5, 4, 5}) {
			t.Errorf("kinds = %+v", kinds)
		}
		if c := kinds["subagent"].usageCost; c.Cost == nil || *c.Cost != 0.25 || c.Source != "reported" {
			t.Errorf("subagent cost = %+v", c)
		}
		rep := f.report("session", 7)
		if len(rep.Rows) != 1 || rep.Rows[0].Key != "oc2-main" || rep.Rows[0].Folder != "/work/delta" || rep.Rows[0].Tokens != (usageTokens{111, 49, 334, 32}) {
			t.Errorf("the subagent session did not roll up to its parent: %+v", rep.Rows)
		}
		if e := engine(rep); e.Status != usageReported || e.Reason != "" {
			t.Errorf("engine = %+v", e)
		}
		if old, next := positions(f); old != 0 || next != 9 {
			t.Errorf("positions = %d and %d, want 0 and 9", old, next)
		}
		// Only what is after the stored position is read.
		o.message2("m-4", "oc2-main", "assistant", "secure-large", 0, 1000, 0, 0, 0, 0)
		if got := f.rows("model")["acme/secure-large"]; got != (usageTokens{1100, 40, 300, 25}) {
			t.Errorf("after an append = %+v", got)
		}
	})

	t.Run("version 2 messages without the session table are still read", func(t *testing.T) {
		f := newUsageFixture(t)
		o := newOpencodeFixture(t, f.home)
		o.upgrade(false)
		o.message2("m-1", "oc2-main", "assistant", "secure-large", 0, 100, 20, 0, 0, 0)
		rep := f.report("session", 7)
		if len(rep.Rows) != 1 || rep.Rows[0].Tokens != (usageTokens{100, 0, 0, 20}) || engine(rep).Status != usageReported {
			t.Errorf("rows = %+v, engine %+v", rep.Rows, engine(rep))
		}
	})

	for name, readOldFirst := range map[string]bool{
		"both in one file, read for the first time after the upgrade": false,
		"both in one file, the old table read before the upgrade":     true,
	} {
		t.Run(name, func(t *testing.T) {
			f := newUsageFixture(t)
			o := newOpencodeFixture(t, f.home)
			o.assistant("msg-1", "oc-1", "secure-large", 9, 0.5, 100, 20, 5, 300, 40, true)
			o.assistant("msg-2", "oc-1", "secure-small", 10, 0, 10, 2, 0, 30, 4, true)
			if readOldFirst {
				if got := f.report("day", 7).Total; got != (usageTokens{110, 44, 330, 27}) {
					t.Fatalf("before the upgrade = %+v", got)
				}
			}
			// The upgrade: new tables, the old messages copied into them, and new work in the new ones only.
			o.upgrade(true)
			o.session2("oc-1", "", "/work/delta")
			o.copyOld()
			o.message2("m-new", "oc-1", "assistant", "secure-large", 0, 1000, 0, 0, 0, 0)
			for range 2 {
				rep := f.report("model", 7)
				if rep.Total != (usageTokens{1110, 44, 330, 27}) {
					t.Errorf("total = %+v, want each message once: 1110, 44, 330, 27", rep.Total)
				}
				if len(rep.Rows) != 2 {
					t.Errorf("rows = %+v", rep.Rows)
				}
			}
			if rows := f.report("session", 7).Rows; len(rows) != 1 || rows[0].Key != "oc-1" {
				t.Errorf("sessions = %+v", rows)
			}
			// A message written to the old table alone, by a version 1 still in use, is counted too.
			o.assistant("msg-late", "oc-1", "secure-small", 11, 0, 5, 0, 0, 0, 0, true)
			if got := f.report("day", 7).Total; got != (usageTokens{1115, 44, 330, 27}) {
				t.Errorf("after a late version 1 message = %+v", got)
			}
			if old, next := positions(f); old != 3 || next != 3 {
				t.Errorf("positions = %d and %d, want 3 and 3: one per table", old, next)
			}
		})
	}
}
