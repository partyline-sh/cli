package relayserver

import (
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/gatewayjoin"
)

func TestMailboxStorageCannotStallLiveFramesThroughRegistration(t *testing.T) {
	for _, operation := range []string{"hello", "approval", "revocation"} {
		t.Run(operation, func(t *testing.T) {
			s := mailboxFixture(t)
			p := &peer{deadline: s.now().Add(time.Minute), control: make(chan packet, 1)}
			s.mu.Lock()
			s.peers[p] = struct{}{}
			entry := &pendingJoin{JoinRequest: JoinRequest{ID: "join", Machine: strings.Repeat("77", 16), Code: "1234", Expires: s.now().Add(time.Minute).UnixMilli()}, result: make(chan gatewayjoin.Result, 1)}
			s.joins[entry.ID] = entry
			s.mu.Unlock()
			t.Cleanup(func() { s.mu.Lock(); delete(s.peers, p); s.mu.Unlock() })
			tx, err := s.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			before := s.db.Stats().WaitCount
			done := make(chan bool, 1)
			go func() {
				if operation == "hello" {
					done <- s.hello(p, frame(1, strings.Repeat("66", 16), map[string]any{"role": "phone", "machine": fixtureID, "token": fixtureToken, "min": 1, "max": 1}))
				} else if operation == "revocation" {
					done <- s.revokeDevice(fixtureID, strings.Repeat("66", 16)) == nil
				} else {
					done <- s.approveJoin(entry.ID, entry.Code, true)
				}
			}()
			deadline := time.After(3 * time.Second)
			for s.db.Stats().WaitCount == before {
				select {
				case <-deadline:
					t.Fatal("registration did not reach storage")
				case <-time.After(time.Millisecond):
				}
			}
			liveMailboxFrames(t, s)
			tx.Rollback()
			if !<-done {
				t.Fatal("registration failed after storage was released")
			}
			if operation == "revocation" && s.hello(p, frame(1, strings.Repeat("66", 16), map[string]any{"role": "phone", "machine": fixtureID, "token": fixtureToken, "min": 1, "max": 1})) {
				t.Fatal("revoked phone registered again")
			}
		})
	}
}
