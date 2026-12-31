package mailbox

import (
	"path/filepath"
	"testing"
	"time"
)

func TestOutboxCollectRetryAndPrune(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "relay")
	o := NewOutbox(dir)
	now := time.Now().UTC()
	for _, source := range []string{"kept", "deleted", "aged-out"} {
		if err := o.CollectAttempt(source, now, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	o = NewOutbox(dir)
	defer o.Close()
	if ready, err := o.CollectReady("kept", now.Add(2*time.Second)); err != nil || ready {
		t.Fatal("restart lost backoff", ready, err)
	}
	if ready, err := o.CollectReady("kept", now.Add(time.Minute)); err != nil || !ready {
		t.Fatal("retry never becomes ready", ready, err)
	}
	if err := o.CollectPruneErrors([]string{"kept"}); err != nil {
		t.Fatal(err)
	}
	if n, err := o.CollectErrors(); err != nil || n != 1 {
		t.Fatal("stale status markers retained", n, err)
	}
	if ready, err := o.CollectReady("deleted", now); err != nil || !ready {
		t.Fatal("stale backoff retained", ready, err)
	}
	if err := o.CollectAttempt("kept", now.Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if n, err := o.CollectErrors(); err != nil || n != 0 {
		t.Fatal("success did not clear failure", n, err)
	}
	if ready, err := o.CollectReady("kept", now); err != nil || !ready {
		t.Fatal("success did not clear backoff", ready, err)
	}
}

func TestOutboxCollectExponentialBackoff(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "relay")
	o := NewOutbox(dir)
	now := time.Now().UTC()
	for i, delay := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour} {
		if err := o.CollectAttempt("stuck", now, true); err != nil {
			t.Fatal(err)
		}
		if err := o.Close(); err != nil {
			t.Fatal(err)
		}
		o = NewOutbox(dir)
		if ready, err := o.CollectReady("stuck", now.Add(delay-time.Nanosecond)); err != nil || ready {
			t.Fatal("backoff too short", i, ready, err)
		}
		now = now.Add(delay)
		if ready, err := o.CollectReady("stuck", now); err != nil || !ready {
			t.Fatal("retry not ready", i, ready, err)
		}
	}
	defer o.Close()
	if err := o.CollectAttempt("stuck", now, false); err != nil {
		t.Fatal(err)
	}
	if err := o.CollectAttempt("stuck", now, true); err != nil {
		t.Fatal(err)
	}
	if ready, err := o.CollectReady("stuck", now.Add(time.Minute)); err != nil || !ready {
		t.Fatal("success did not reset growth", ready, err)
	}
	if err := o.CollectPruneErrors(nil); err != nil {
		t.Fatal(err)
	}
	if err := o.CollectAttempt("stuck", now, true); err != nil {
		t.Fatal(err)
	}
	if ready, err := o.CollectReady("stuck", now.Add(time.Minute)); err != nil || !ready {
		t.Fatal("prune did not reset growth", ready, err)
	}
}
