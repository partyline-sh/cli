package relayserver

import (
	"encoding/base64"
	"sync"
	"testing"
)

func TestMailboxConcurrentConflictAndRollback(t *testing.T) {
	s := mailboxFixture(t)
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for _, data := range []string{"YQ==", "Yg=="} {
		wg.Add(1)
		go func(data string) {
			defer wg.Done()
			codes <- mailboxPost(s, "/mailbox/put", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken, "envelopes": []mailboxEnvelope{{Seq: 1, Data: data}}}).Code
		}(data)
	}
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatal(counts)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_mailbox BEFORE INSERT ON mailbox_envelopes WHEN NEW.seq=3 BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	w := mailboxPost(s, "/mailbox/put", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken, "envelopes": []mailboxEnvelope{{Seq: 2, Data: "YQ=="}, {Seq: 3, Data: "YQ=="}}})
	if w.Code != 500 {
		t.Fatal(w.Code)
	}
	var high, count int
	s.db.QueryRow("SELECT high FROM mailbox").Scan(&high)
	s.db.QueryRow("SELECT COUNT(*) FROM mailbox_envelopes").Scan(&count)
	if high != 1 || count != 1 {
		t.Fatal(high, count)
	}
}

func TestMailboxCiphertextSizeBoundary(t *testing.T) {
	s := mailboxFixture(t)
	for _, size := range []int{32769, 32768} {
		w := mailboxPost(s, "/mailbox/put", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": fixtureToken, "envelopes": []mailboxEnvelope{{Seq: 1, Data: base64.StdEncoding.EncodeToString(make([]byte, size))}}})
		want := 200
		if size > 32768 {
			want = 403
		}
		if w.Code != want {
			t.Fatal(size, w.Code)
		}
	}
}
