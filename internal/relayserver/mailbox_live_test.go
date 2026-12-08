package relayserver

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type heldMailboxBody struct{ entered, release chan struct{} }

func (b *heldMailboxBody) Read([]byte) (int, error) { close(b.entered); <-b.release; return 0, io.EOF }
func (*heldMailboxBody) Close() error               { return nil }

// Exercise the same routing and queue used by socket readers, without a network.
func liveMailboxFrames(t *testing.T, s *Server) {
	t.Helper()
	phone := &peer{id: mailboxPhone, role: "phone", machine: fixtureID}
	machine := &peer{id: fixtureID, role: "machine", queue: make(chan packet, 1)}
	s.mu.Lock()
	s.peers[phone], s.peers[machine] = struct{}{}, struct{}{}
	s.mu.Unlock()
	done := make(chan bool, 1)
	go func() {
		for i := 0; i < 100; i++ {
			data := frame(2, mailboxPhone, i)
			s.mu.Lock()
			ok := s.routeLocked(phone, data)
			s.mu.Unlock()
			item := <-machine.queue
			if !ok || !bytes.Equal(item.data, data) {
				done <- false
				return
			}
			s.mu.Lock()
			machine.queuedBytes -= len(item.data)
			s.mu.Unlock()
		}
		done <- true
	}()
	select {
	case ok := <-done:
		if !ok {
			t.Error("live frame changed or refused")
		}
	case <-time.After(3 * time.Second):
		t.Error("mailbox stalled live frames")
	}
	// Test peers have no sockets; keep fixture cleanup from trying to close them.
	// On failure the caller releases held work before cleanup takes this lock.
	t.Cleanup(func() { s.mu.Lock(); delete(s.peers, phone); delete(s.peers, machine); s.mu.Unlock() })
}

func TestMailboxHeldBodyDoesNotBlockLiveFrames(t *testing.T) {
	s := mailboxFixture(t)
	body := &heldMailboxBody{make(chan struct{}), make(chan struct{})}
	r := httptest.NewRequest("POST", "https://relay.test/mailbox/list", body)
	done := make(chan struct{})
	go func() { defer close(done); s.ServeHTTP(httptest.NewRecorder(), r) }()
	<-body.entered
	liveMailboxFrames(t, s)
	close(body.release)
	<-done
}

func TestMailboxWaitingForStorageDoesNotBlockLiveFrames(t *testing.T) {
	s := mailboxFixture(t)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	before := s.db.Stats().WaitCount
	done := make(chan int, 1)
	go func() {
		done <- mailboxPost(s, "/mailbox/list", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": mailboxDevice}).Code
	}()
	deadline := time.After(3 * time.Second)
	for s.db.Stats().WaitCount == before {
		select {
		case <-deadline:
			t.Fatal("request did not reach storage")
		case <-time.After(time.Millisecond):
		}
	}
	liveMailboxFrames(t, s)
	tx.Rollback()
	if code := <-done; code != 200 {
		t.Fatal(code)
	}
}

func TestMailboxFloodDoesNotBlockLiveFrames(t *testing.T) {
	s := mailboxFixture(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	codes := make(chan int, 800)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 100; j++ {
				codes <- mailboxPost(s, "/mailbox/list", map[string]any{"id": fixtureID, "phone": mailboxPhone, "token": mailboxDevice}).Code
			}
		}()
	}
	close(start)
	liveMailboxFrames(t, s)
	wg.Wait()
	close(codes)
	counts := map[int]int{}
	for code := range codes {
		counts[code]++
	}
	if counts[200] != 120 || counts[429] != 680 {
		t.Fatal(counts)
	}
}

func TestMailboxCancelledStorageWait(t *testing.T) {
	s := mailboxFixture(t)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("POST", "https://relay.test/mailbox/list", nil).WithContext(ctx)
	if _, _, err := s.runMailbox(r, mailboxRequest{}); err == nil {
		t.Fatal("cancelled storage wait succeeded")
	}
}
