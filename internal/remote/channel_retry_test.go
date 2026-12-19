package remote

import (
	"errors"
	"testing"
	"time"
)

func TestAuthorizedSnapshotFailureKeepsLease(t *testing.T) {
	for _, topic := range []string{"%1", "transcript:%1"} {
		t.Run(topic, func(t *testing.T) {
			p, _, _ := channelPeers(t)
			now := time.Now()
			p.TopicAccess = func(string) error { return nil }
			p.leases[topic] = &lease{until: now.Add(time.Minute), mode: "focus"}
			if err := p.Collect(now, 0, func(string, string) (any, error) { return nil, errors.New("transient read") }); err != nil {
				t.Fatal(err)
			}
			if p.leases[topic] == nil {
				t.Fatal("collection failure cancelled lease")
			}
			calls := 0
			if err := p.Collect(now.Add(10*time.Second), 0, func(string, string) (any, error) { calls++; return "recovered", nil }); err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatal("did not retry", calls)
			}
			p.TopicAccess = func(string) error { return errors.New("access refused") }
			if err := p.Collect(now.Add(20*time.Second), 0, func(string, string) (any, error) { t.Fatal("read refused topic"); return nil, nil }); err != nil {
				t.Fatal(err)
			}
			if p.leases[topic] != nil {
				t.Fatal("refusal retained lease")
			}
		})
	}
}

type temporaryAccessError struct{}

func (temporaryAccessError) Error() string   { return "process evidence temporarily unavailable" }
func (temporaryAccessError) Temporary() bool { return true }

func TestTemporaryTopicAccessKeepsLease(t *testing.T) {
	p, _, _ := channelPeers(t)
	now := time.Now()
	p.leases["%1"] = &lease{until: now.Add(time.Minute), mode: "focus"}
	p.TopicAccess = func(string) error { return temporaryAccessError{} }
	if err := p.Collect(now, 0, func(string, string) (any, error) { t.Fatal("read during unavailable policy"); return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if p.leases["%1"] == nil {
		t.Fatal("temporary failure cancelled lease")
	}
	p.TopicAccess = func(string) error { return nil }
	calls := 0
	if err := p.Collect(now.Add(time.Second), 0, func(string, string) (any, error) { calls++; return "recovered", nil }); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
