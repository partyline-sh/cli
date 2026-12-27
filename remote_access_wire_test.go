package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/remote"
	"partyline.sh/partyline/internal/terminalstream"
)

// phoneWirePlain gives a test the raw decrypted batches of the wire it opened for a phone, for
// messages (fragments) that do not fit remote.Message.
var phoneWirePlain = map[string]func(...remote.Message) []byte{}
var phoneWireFrame = map[string]func(terminalstream.Event) []remote.Message{}

// Production authenticated channel and snapshot collection, with a private test phone.
func phoneAccessWire(t *testing.T, route string) func(...remote.Message) []remote.Message {
	t.Helper()
	machine, err := pairStatic()
	if err != nil {
		t.Fatal(err)
	}
	phone, err := noise.DH25519.GenerateKeypair(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]remotePhone{{ID: route, Static: phone.Public}})
	if err := os.WriteFile(filepath.Join(relayDir(), "phones.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	c := newRemoteChannel()
	c.inputs = &remoteInputStore{phones: map[string]*remoteInputHistory{}}
	t.Cleanup(func() {
		c.inputs.workers.Wait()
		c.drop(route)
		if c.term != nil {
			c.term.Close()
		}
	})
	h, err := remote.NewNoise(remote.NoiseConfig{Pattern: "KK", Initiator: true, Static: phone, PeerStatic: machine.Public})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first, _, _, _ := h.WriteMessage(nil, nil)
	if err := c.receive(route, first, now); err != nil {
		t.Fatal(err)
	}
	_, send, receive, err := h.ReadMessage(nil, c.pending[route])
	if err != nil {
		t.Fatal(err)
	}
	delete(c.pending, route)
	// plain sends messages, runs one batch and returns that batch's decrypted bytes for this phone.
	plain := func(messages ...remote.Message) []byte {
		t.Helper()
		now = now.Add(time.Second)
		if len(messages) > 0 {
			raw, _ := json.Marshal(messages)
			wire, err := send.Encrypt(nil, nil, raw)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.receive(route, wire, now); err != nil {
				t.Fatal(err)
			}
		}
		batch, err := c.batch(now)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch) == 0 {
			return nil
		}
		n := int(binary.BigEndian.Uint32(batch[16:20]))
		raw, err := receive.Decrypt(nil, nil, batch[20:20+n])
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	phoneWirePlain[route] = plain
	// frame runs one terminal event through the production per-frame path and decrypts the result.
	phoneWireFrame[route] = func(event terminalstream.Event) []remote.Message {
		t.Helper()
		batch, err := c.terminalFrame(event)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch) == 0 {
			return nil
		}
		n := int(binary.BigEndian.Uint32(batch[16:20]))
		raw, err := receive.Decrypt(nil, nil, batch[20:20+n])
		if err != nil {
			t.Fatal(err)
		}
		var messages []remote.Message
		if err := json.Unmarshal(raw, &messages); err != nil {
			t.Fatal(err)
		}
		return messages
	}
	return func(messages ...remote.Message) []remote.Message {
		t.Helper()
		decode := func(raw []byte) []remote.Message {
			if len(raw) == 0 {
				return nil
			}
			var result []remote.Message
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			return result
		}
		decodeWire := func(batch []byte) []remote.Message {
			if len(batch) == 0 {
				return nil
			}
			n := int(binary.BigEndian.Uint32(batch[16:20]))
			raw, err := receive.Decrypt(nil, nil, batch[20:20+n])
			if err != nil {
				t.Fatal(err)
			}
			return decode(raw)
		}
		batch := plain(messages...)
		result := decode(batch)
		for _, msg := range messages {
			if len(msg.Type) < 5 || msg.Type[:5] != "term_" || msg.Type == "term_ack" || c.termEvents == nil {
				continue
			}
			found := false
			for _, r := range result {
				found = found || r.ID == msg.ID
			}
			if found {
				continue
			}
			deadline := time.After(2 * time.Second)
			for !found {
				select {
				case event := <-c.termEvents:
					wire, err := c.terminalFrame(event)
					if err != nil {
						t.Fatal(err)
					}
					decoded := decodeWire(wire)
					result = append(result, decoded...)
					for _, r := range decoded {
						found = found || r.ID == msg.ID && (r.Type == "term_result" || r.Type == "term_input_ack")
					}
				case <-deadline:
					t.Fatal("missing terminal result", msg.Type)
				}
			}
		}
		return result
	}
}
