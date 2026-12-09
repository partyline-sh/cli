package relayserver

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMailboxTLSAndTrustedProxy(t *testing.T) {
	s := mailboxFixture(t)
	for _, c := range []struct {
		address, proto string
		status         int
	}{
		{"127.0.0.1:1234", "https", 200},
		{"127.0.0.1:1234", "http", 403},
		{"127.0.0.1:1234", "", 403},
		{"192.0.2.1:1234", "https", 403},
		{"127.0.0.1:1234", "http, https", 403},
	} {
		r := httptest.NewRequest("POST", "http://relay.test/mailbox/list", strings.NewReader(`{"id":"`+fixtureID+`","phone":"`+mailboxPhone+`","token":"`+mailboxDevice+`"}`))
		r.RemoteAddr = c.address
		r.Header.Set("X-Forwarded-Proto", c.proto)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != c.status {
			t.Fatal(c, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "https://relay.test/mailbox/list", strings.NewReader("{}"))
	r.Header.Set("Origin", "https://foreign.test")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}

func TestMailboxFailureBudgetDurableBoundedAndIsolated(t *testing.T) {
	s := mailboxFixture(t)
	body := map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": strings.Repeat("99", 32)}
	for i := 0; i < 32; i++ {
		if w := mailboxPost(s, "/mailbox/list", body); w.Code != 403 {
			t.Fatal(i, w.Code)
		}
	}
	// The reached budget survives loss of all in-memory state.
	s.mailboxFailures = nil
	body["token"] = mailboxDevice
	if w := mailboxPost(s, "/mailbox/list", body); w.Code != 429 {
		t.Fatal(w.Code)
	}
	r := httptest.NewRequest("POST", "https://relay.test/mailbox/list", strings.NewReader(`{"id":"`+fixtureID+`","phone":"`+mailboxPhone+`","token":"`+mailboxDevice+`"}`))
	r.RemoteAddr = "198.51.100.1:1234"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, err := s.db.Exec("UPDATE mailbox_failures SET until=0"); err != nil {
		t.Fatal(err)
	}
	s.purge()
	if w = mailboxPost(s, "/mailbox/list", body); w.Code != 200 {
		t.Fatal(w.Code)
	}
	for i := 0; i < 257; i++ {
		tx, err := s.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		code, _, err := s.mailboxFailure(tx, string(rune(i)))
		if err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
		want := 403
		if i == 256 {
			want = 429
		}
		if code != want {
			t.Fatal(i, code)
		}
	}
	if len(s.mailboxFailures) != 256 {
		t.Fatal("unbounded failure memory")
	}
}

func TestMailboxLegacyRequestsLeaveMailboxEmpty(t *testing.T) {
	s := mailboxFixture(t)
	w := mailboxPost(s, "/status", map[string]any{"id": fixtureID, "token": fixtureToken})
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	for _, table := range []string{"mailbox", "mailbox_envelopes", "mailbox_failures"} {
		var count int
		if err := s.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil || count != 0 {
			t.Fatal(table, count, err)
		}
	}
}
