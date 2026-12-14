package remote

import (
	"encoding/json"
	"testing"
	"time"
)

func TestMailboxCommandsUseEncryptedCapability(t *testing.T) {
	p, send, _ := channelPeers(t)
	var capabilities []bool
	p.Command = func(m Message, _ time.Time) Message {
		capabilities = append(capabilities, p.Mailbox)
		return Message{Type: "delivery_result", ID: m.ID}
	}
	for _, messages := range [][]Message{
		{{Type: "delivery_set", ID: "old"}},
		{{Type: "hello", Data: map[string]any{"capabilities": []string{"mailbox"}}}, {Type: "delivery_set", ID: "new"}, {Type: "delivery_mute", ID: "mute"}, {Type: "push_info"}, {Type: "push_set"}},
	} {
		raw, _ := json.Marshal(messages)
		wire, err := send.Encrypt(nil, nil, raw)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Read(wire, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if len(capabilities) != 5 || capabilities[0] || !capabilities[1] || !capabilities[2] || !capabilities[3] || !capabilities[4] {
		t.Fatal(capabilities)
	}
	if len(p.control) != 5 || p.control[1].ID != "new" {
		t.Fatal("missing command results")
	}
}
