package relayserver

import (
	"encoding/json"
	"testing"
)

func TestMailboxPutCapacityAtomicEviction(t *testing.T) {
	s := mailboxFixture(t)
	body := map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken,
		"envelopes": []mailboxEnvelope{{Seq: 1, Data: "YQ=="}, {Seq: 2, Data: "Yg=="}}}
	if w := mailboxPost(s, "/mailbox/put", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// Seed accounting at the boundary without writing 100 MB of test ciphertext.
	if _, err := s.db.Exec("UPDATE mailbox_envelopes SET size=? WHERE seq=1", mailboxCapacity-1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE mailbox SET bytes=?", mailboxCapacity); err != nil {
		t.Fatal(err)
	}
	assertState := func(high, lost, bytes, count int64) {
		t.Helper()
		var h, l, b, n int64
		if err := s.db.QueryRow("SELECT high,lost,bytes FROM mailbox").Scan(&h, &l, &b); err != nil {
			t.Fatal(err)
		}
		if err := s.db.QueryRow("SELECT COUNT(*) FROM mailbox_envelopes").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if h != high || l != lost || b != bytes || n != count {
			t.Fatal(h, l, b, n)
		}
	}
	// A retry at exactly capacity retains every envelope and changes no accounting.
	if w := mailboxPost(s, "/mailbox/put", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	assertState(2, 0, mailboxCapacity, 2)
	if _, err := s.db.Exec(`CREATE TRIGGER fail_eviction BEFORE DELETE ON mailbox_envelopes BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	body["envelopes"] = []mailboxEnvelope{{Seq: 3, Data: "Yw=="}}
	if w := mailboxPost(s, "/mailbox/put", body); w.Code != 500 {
		t.Fatal(w.Code)
	}
	// An eviction failure rolls back the upload, byte count and tombstone together.
	assertState(2, 0, mailboxCapacity, 2)
	if _, err := s.db.Exec("DROP TRIGGER fail_eviction"); err != nil {
		t.Fatal(err)
	}
	if w := mailboxPost(s, "/mailbox/put", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	assertState(3, 1, 2, 2)
	// No purge: the immediately following list already exposes the capacity gap.
	w := mailboxPost(s, "/mailbox/list", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": mailboxDevice})
	var got struct {
		Envelopes  []mailboxEnvelope
		Tombstones []struct{ From, To int64 }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || len(got.Envelopes) != 2 || got.Envelopes[0].Seq != 2 || got.Envelopes[1].Seq != 3 || len(got.Tombstones) != 1 || got.Tombstones[0].From != 1 || got.Tombstones[0].To != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	// Retries of evicted and retained positions remain safe.
	body["envelopes"] = []mailboxEnvelope{{Seq: 1, Data: "YQ=="}, {Seq: 3, Data: "Yw=="}}
	if w := mailboxPost(s, "/mailbox/put", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	assertState(3, 1, 2, 2)
}

func TestMailboxPutEvictsMultipleOldestEnvelopesOnlyForTargetPhone(t *testing.T) {
	s := mailboxFixture(t)
	for _, phone := range []string{mailboxPhone, "66666666666666666666666666666666"} {
		if _, err := s.db.Exec("INSERT INTO mailbox(machine,phone,high,bytes) VALUES(?,?,2,?)", fixtureID, phone, mailboxCapacity); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("INSERT INTO mailbox_envelopes(machine,phone,seq,data,size,at) VALUES(?,?,1,'YQ==',1,?),(?,?,2,'Yg==',?,?)", fixtureID, phone, s.now().UnixMilli(), fixtureID, phone, mailboxCapacity-1, s.now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	w := mailboxPost(s, "/mailbox/put", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken, "envelopes": []mailboxEnvelope{{Seq: 3, Data: "Y2M="}}})
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, c := range []struct {
		phone              string
		lost, bytes, count int64
	}{
		{mailboxPhone, 2, 2, 1}, {"66666666666666666666666666666666", 0, mailboxCapacity, 2},
	} {
		var lost, bytes, count int64
		if err := s.db.QueryRow("SELECT lost,bytes,(SELECT COUNT(*) FROM mailbox_envelopes e WHERE e.machine=m.machine AND e.phone=m.phone) FROM mailbox m WHERE machine=? AND phone=?", fixtureID, c.phone).Scan(&lost, &bytes, &count); err != nil {
			t.Fatal(err)
		}
		if lost != c.lost || bytes != c.bytes || count != c.count {
			t.Fatal(c.phone, lost, bytes, count)
		}
	}
}
