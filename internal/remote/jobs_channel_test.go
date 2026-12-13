package remote

import (
	"encoding/json"
	"testing"
	"time"
)

func TestJobsSubscriptionDeliversStructuredSnapshot(t *testing.T) {
	p, send, receive := channelPeers(t)
	now := time.Now()
	raw, err := json.Marshal([]Message{{Type: "sub", Pane: "jobs", Mode: "focus"}})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := send.Encrypt(nil, nil, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Read(wire, now); err != nil {
		t.Fatal(err)
	}
	snapshot := map[string]any{"rows": []any{map[string]any{"id": "news", "approved": true}}, "limited": false}
	if err := p.Collect(now, 0, func(topic, mode string) (any, error) {
		if topic != "jobs" || mode != "focus" {
			t.Fatalf("unexpected subscription %q %q", topic, mode)
		}
		return snapshot, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Prepare(); err != nil {
		t.Fatal(err)
	}
	wire, err = p.Flush()
	if err != nil {
		t.Fatal(err)
	}
	plain, err := receive.Decrypt(nil, nil, wire)
	if err != nil {
		t.Fatal(err)
	}
	var messages []struct {
		Type string          `json:"type"`
		Pane string          `json:"pane"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(plain, &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].Type != "jobs" || messages[0].Pane != "" {
		t.Fatalf("jobs routed as pane output: %s", plain)
	}
	want, _ := json.Marshal(snapshot)
	if string(messages[0].Data) != string(want) {
		t.Fatalf("snapshot changed: %s", plain)
	}
}
