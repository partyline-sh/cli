package relayserver

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMailboxRetentionCapacityAndTombstones(t *testing.T) {
	s := mailboxFixture(t)
	body := map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken, "envelopes": []mailboxEnvelope{{Seq: 1, Data: "YQ=="}, {Seq: 2, Data: "Yg=="}, {Seq: 3, Data: "Yw=="}}}
	if w := mailboxPost(s, "/mailbox/put", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, err := s.db.Exec("UPDATE mailbox_envelopes SET at=? WHERE seq=1", time.Now().Add(-mailboxRetention).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE mailbox_envelopes SET size=? WHERE seq=2", mailboxCapacity); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE mailbox SET bytes=?", mailboxCapacity+2); err != nil {
		t.Fatal(err)
	}
	s.purge()
	w := mailboxPost(s, "/mailbox/list", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": mailboxDevice})
	var got struct {
		High, Ack  int
		Tombstones []struct{ From, To int }
		Envelopes  []mailboxEnvelope
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.High != 3 || len(got.Tombstones) != 1 || got.Tombstones[0].From != 1 || got.Tombstones[0].To != 2 || len(got.Envelopes) != 1 || got.Envelopes[0].Seq != 3 {
		t.Fatal(w.Body.String())
	}
	var bytes int
	if err := s.db.QueryRow("SELECT bytes FROM mailbox").Scan(&bytes); err != nil || bytes != 1 {
		t.Fatal(bytes, err)
	}
	body["envelopes"] = []mailboxEnvelope{{Seq: 2, Data: "Yg=="}, {Seq: 3, Data: "Yw=="}, {Seq: 4, Data: "ZA=="}}
	if w = mailboxPost(s, "/mailbox/put", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, err := s.db.Exec("UPDATE mailbox_envelopes SET at=?", time.Now().Add(-mailboxRetention).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	s.purge()
	if err := s.db.QueryRow("SELECT bytes FROM mailbox").Scan(&bytes); err != nil || bytes != 0 {
		t.Fatal(bytes, err)
	}
	body["token"] = mailboxDevice
	body["seq"] = 4
	if w = mailboxPost(s, "/mailbox/ack", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	w = mailboxPost(s, "/mailbox/list", body)
	if !strings.Contains(w.Body.String(), `"tombstones":[]`) {
		t.Fatal(w.Body.String())
	}
}

func TestMailboxUpgradePrivateFilesAndPersistence(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "relay.sqlite")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// A database with the complete old relay schema, before mailbox existed.
	_, err = db.Exec(`CREATE TABLE machines(id TEXT PRIMARY KEY,hash TEXT NOT NULL);
 CREATE TABLE devices(machine TEXT NOT NULL,phone TEXT NOT NULL,hash TEXT NOT NULL,PRIMARY KEY(machine,phone));
 CREATE TABLE invites(hash TEXT PRIMARY KEY,expires INTEGER NOT NULL);
 CREATE TABLE device_invites(hash TEXT PRIMARY KEY,machine TEXT NOT NULL,route TEXT NOT NULL UNIQUE,expires INTEGER NOT NULL);
 CREATE TABLE incoming(day TEXT PRIMARY KEY,count INTEGER NOT NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	c := Config{Database: path, Origin: "https://relay.test", InitialID: fixtureID, InitialHash: Digest(fixtureToken)}
	s, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("INSERT INTO devices VALUES(?,?,?)", fixtureID, mailboxPhone, Digest(mailboxDevice)); err != nil {
		s.Close()
		t.Fatal(err)
	}
	locked := strings.Repeat("55", 32)
	body := map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken, "digest": Digest(locked), "envelopes": []mailboxEnvelope{{Seq: 1, Data: "YQ=="}}}
	for _, route := range []string{"token", "put"} {
		if w := mailboxPost(s, "/mailbox/"+route, body); w.Code != 200 {
			s.Close()
			t.Fatal(w.Code)
		}
	}
	assertPrivate := func() {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			st, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode().Perm() != 0600 {
				t.Fatalf("%s: %o", entry.Name(), st.Mode().Perm())
			}
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{fixtureToken, mailboxDevice, locked} {
				if strings.Contains(string(raw), secret) {
					t.Fatal("raw credential persisted")
				}
			}
		}
		st, err := os.Stat(dir)
		if err != nil || st.Mode().Perm() != 0700 {
			t.Fatal("directory permissions", err)
		}
	}
	assertPrivate()
	s.Close()
	s, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	body["token"] = locked
	w := mailboxPost(s, "/mailbox/list", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"high":1`) {
		t.Fatal(w.Code, w.Body.String())
	}
	body["seq"] = 1
	if w = mailboxPost(s, "/mailbox/ack", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	assertPrivate()
}
