package relayserver

import (
	"strconv"
	"sync"
	"testing"
)

func TestMailboxFailureCountsHaveIndependentLock(t *testing.T) {
	s := mailboxFixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Partial budgets require no SQL; exercise concurrent access directly,
			// without relying on SQLite or the peer lock to serialize the map.
			code, _, err := s.mailboxFailure(nil, strconv.Itoa(i))
			if code != 403 || err != nil {
				t.Errorf("failure count: %d %v", code, err)
			}
		}(i)
	}
	wg.Wait()
	s.mailboxFailureMu.Lock()
	defer s.mailboxFailureMu.Unlock()
	if len(s.mailboxFailures) != 64 {
		t.Fatal(len(s.mailboxFailures))
	}
}
