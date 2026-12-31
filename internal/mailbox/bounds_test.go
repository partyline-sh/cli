package mailbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"reflect"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestIncompressibleEnvelopeBounds(t *testing.T) {
	c, m, p := config(t, vectors(t)[0])
	message := vectors(t)[0].Messages[0]
	// Deterministic synthetic entropy: no network, filesystem, or random fixture.
	var entropy []byte
	for i := uint32(0); len(entropy) < 45000; i++ {
		sum := sha256.Sum256(binary.BigEndian.AppendUint32(nil, i))
		entropy = append(entropy, sum[:]...)
	}
	message.Text = base64.StdEncoding.EncodeToString(entropy[:45000])
	plain, err := encode([]Message{message})
	if err != nil {
		t.Fatal(err)
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	compressed := enc.EncodeAll(plain, nil)
	enc.Close()
	if len(compressed)+48 <= MaxCiphertext {
		t.Fatal("fixture compresses below the envelope limit")
	}
	if _, err := Seal(c, m, p.Public, []Message{message}); err == nil || err.Error() != "mailbox: split required" {
		t.Fatalf("Seal must reject oversize text: %v", err)
	}

	// Bypass Seal's guard to create an authenticated, valid oversized envelope.
	h, err := handshake(c, m, p.Public, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	wire, _, _, err := h.WriteMessage(nil, compressed)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire) <= MaxCiphertext {
		t.Fatal("fixture envelope is not oversized")
	}
	receiver, err := handshake(c, p, m.Public, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _, _, err := receiver.ReadMessage(nil, wire)
	if err != nil || !bytes.Equal(got, compressed) {
		t.Fatal("fixture must authenticate", err)
	}
	if _, err := Open(c, p, m.Public, wire); err == nil || err.Error() != "mailbox: invalid envelope size" {
		t.Fatalf("Open must reject oversize before decoding: %v", err)
	}

	parts, err := Split(message)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) < 2 {
		t.Fatal("oversize text was not split")
	}
	var received []Message
	for i, part := range parts {
		c.Sequence = uint64(i + 1)
		wire, err := Seal(c, m, p.Public, []Message{part})
		if err != nil {
			t.Fatal(err)
		}
		if len(wire) > MaxCiphertext {
			t.Fatalf("part %d exceeds the envelope limit: %d", i, len(wire))
		}
		opened, err := Open(c, p, m.Public, wire)
		if err != nil {
			t.Fatal(err)
		}
		received = append(received, opened...)
	}
	joined, err := Join(received)
	if err != nil || !reflect.DeepEqual(joined, message) {
		t.Fatal("incompressible text roundtrip mismatch", err)
	}
}
