package mailbox

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestSplitSealOpenJoin(t *testing.T) {
	v := vectors(t)[0]
	c, m, p := config(t, v)
	message := v.Messages[0]
	message.Text = strings.Repeat("中文👋\x00<&\n", 15000)
	parts, e := Split(message)
	if e != nil {
		t.Fatal(e)
	}
	if len(parts) < 2 {
		t.Fatal("not split")
	}
	var received []Message
	for i, part := range parts {
		c.Sequence = uint64(i + 1)
		wire, e := Seal(c, m, p.Public, []Message{part})
		if e != nil {
			t.Fatal(e)
		}
		if len(wire) > MaxCiphertext {
			t.Fatal("oversize envelope")
		}
		opened, e := Open(c, p, m.Public, wire)
		if e != nil {
			t.Fatal(e)
		}
		received = append(received, opened...)
	}
	joined, e := Join(received)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(joined, message) {
		t.Fatal("roundtrip mismatch")
	}
	if _, e = Join(parts[:len(parts)-1]); e == nil {
		t.Fatal("missing part accepted")
	}
	for _, name := range []string{"duplicate", "order", "metadata", "truncated", "changed", "digest"} {
		t.Run(name, func(t *testing.T) {
			bad := append([]Message(nil), parts...)
			switch name {
			case "duplicate":
				bad[1] = bad[0]
			case "order":
				bad[0], bad[1] = bad[1], bad[0]
			case "metadata":
				bad[1].Rev++
			case "truncated":
				bad[1].Text = bad[1].Text[:len(bad[1].Text)-1]
			case "changed":
				bad[1].Text += "x"
			case "digest":
				p := *bad[1].Part
				p.SHA256 = strings.Repeat("0", 64)
				bad[1].Part = &p
			}
			if _, e := Join(bad); e == nil {
				t.Fatal("invalid parts accepted")
			}
		})
	}
	small := v.Messages[0]
	one, e := Split(small)
	if e != nil {
		t.Fatal(e)
	}
	got, e := Join(one)
	if e != nil || !reflect.DeepEqual(got, small) {
		t.Fatal("single message mismatch")
	}
}

func TestSharedPartsJoin(t *testing.T) {
	vs := vectors(t)
	got, e := Join([]Message{vs[2].Messages[0], vs[3].Messages[0]})
	if e != nil || got.Text != "first 👋last 中文" || got.Part != nil {
		t.Fatal("fixed parts mismatch", e)
	}
}

func TestRejectInvalidPayloads(t *testing.T) {
	v := vectors(t)[0]
	c, m, p := config(t, v)
	enc, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if e != nil {
		t.Fatal(e)
	}
	defer enc.Close()
	for _, plain := range [][]byte{
		[]byte(`[]`), []byte(`{}`), []byte(`[null]`), []byte(`[{}]`), []byte(`[{"v":1,"conversation":"x","id":"x","rev":-1,"at":"x","kind":"chat","text":"x"}]`),
		bytes.Repeat([]byte{'a'}, MaxPlaintext+1),
	} {
		compressed := enc.EncodeAll(plain, nil)
		h, e := handshake(c, m, p.Public, true, nil)
		if e != nil {
			t.Fatal(e)
		}
		wire, _, _, e := h.WriteMessage(nil, compressed)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = Open(c, p, m.Public, wire); e == nil {
			t.Fatal("invalid payload accepted")
		}
	}
	for _, compressed := range [][]byte{{1, 2, 3}, unhex(t, v.Compressed)[:5]} {
		h, _ := handshake(c, m, p.Public, true, nil)
		wire, _, _, _ := h.WriteMessage(nil, compressed)
		if _, e = Open(c, p, m.Public, wire); e == nil {
			t.Fatal("invalid zstd accepted")
		}
	}
	for _, mutate := range []func(*Message){
		func(m *Message) { m.V = 2 }, func(m *Message) { m.Kind = "unknown" }, func(m *Message) { m.Rev = 1 << 53 },
		func(m *Message) { m.Text = "\xff" }, func(m *Message) { m.Text = strings.Repeat("x", MaxPlaintext+1) },
		func(m *Message) { m.Part = &Part{Index: 0, Total: 2, SHA256: strings.Repeat("0", 64)} },
	} {
		msg := v.Messages[0]
		mutate(&msg)
		if _, e := Split(msg); e == nil {
			t.Fatal("invalid message accepted")
		}
	}
}
