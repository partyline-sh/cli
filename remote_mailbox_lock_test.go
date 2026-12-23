package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestMailboxCollectionSkipsNetworkHeldPhoneLock(t *testing.T) {
	c, p, _, _ := mailboxSendFixture(t, 1)
	if err := savePendingRemoteRevokes([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return mailboxResponse(200, `{"ok":true}`)
	})
	done := make(chan error, 1)
	go func() { done <- flushRemoteRevokes(context.Background(), c, "token") }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("revoke did not start")
	}
	collected := false
	returned := make(chan error, 1)
	go func() { returned <- withMailboxCollectLock(func() error { collected = true; return nil }) }()
	select {
	case err := <-returned:
		if err != nil || collected {
			t.Errorf("collection did not skip held lock: %v %v", collected, err)
		}
	case <-time.After(time.Second):
		t.Error("collection blocked on network")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := withMailboxCollectLock(func() error { collected = true; return nil }); err != nil || !collected {
		t.Fatal("collection did not resume", err)
	}
}
