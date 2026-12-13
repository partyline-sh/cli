package mailbox

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/flynn/noise"
)

type vector struct {
	Name, Machine, Route, Sequence, MachinePrivate, PhonePrivate, Ephemeral string
	Messages                                                                []Message
	Compressed, Ciphertext                                                  string
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, e := hex.DecodeString(s)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func key(t *testing.T, seed []byte) noise.DHKey {
	t.Helper()
	k, e := noise.DH25519.GenerateKeypair(bytes.NewReader(seed))
	if e != nil {
		t.Fatal(e)
	}
	return k
}
func vectors(t *testing.T) []vector {
	t.Helper()
	b, e := os.ReadFile("testdata/envelopes.json")
	if e != nil {
		t.Fatal(e)
	}
	var v []vector
	if e = json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	return v
}
func config(t *testing.T, v vector) (Context, noise.DHKey, noise.DHKey) {
	t.Helper()
	seq, e := strconv.ParseUint(v.Sequence, 10, 64)
	if e != nil {
		t.Fatal(e)
	}
	return Context{v.Machine, v.Route, seq}, key(t, unhex(t, v.MachinePrivate)), key(t, unhex(t, v.PhonePrivate))
}

func TestSharedVectors(t *testing.T) {
	for _, v := range vectors(t) {
		t.Run(v.Name, func(t *testing.T) {
			c, m, p := config(t, v)
			got, e := Open(c, p, m.Public, unhex(t, v.Ciphertext))
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(got, v.Messages) {
				t.Fatal("message mismatch")
			}
			fresh, e := Seal(c, m, p.Public, v.Messages)
			if e != nil {
				t.Fatal(e)
			}
			got, e = Open(c, p, m.Public, fresh)
			if e != nil || !reflect.DeepEqual(got, v.Messages) {
				t.Fatal("fresh seal/open mismatch", e)
			}
			h, e := handshake(c, m, p.Public, true, bytes.NewReader(unhex(t, v.Ephemeral)))
			if e != nil {
				t.Fatal(e)
			}
			wire, _, _, e := h.WriteMessage(nil, unhex(t, v.Compressed))
			if e != nil {
				t.Fatal(e)
			}
			if hex.EncodeToString(wire) != v.Ciphertext {
				t.Fatal("Noise K bytes differ")
			}
			if v.Name != "raw" {
				wire, e = seal(c, m, p.Public, v.Messages, bytes.NewReader(unhex(t, v.Ephemeral)))
				if e != nil {
					t.Fatal(e)
				}
				if hex.EncodeToString(wire) != v.Ciphertext {
					t.Fatal("seal bytes differ")
				}
			}
		})
	}
}

func TestRejectWrongRecipientAndContext(t *testing.T) {
	v := vectors(t)[0]
	c, m, p := config(t, v)
	wire := unhex(t, v.Ciphertext)
	wrong := key(t, bytes.Repeat([]byte{99}, 32))
	for _, name := range []string{"phone", "machine-key", "machine-id", "route", "number"} {
		t.Run(name, func(t *testing.T) {
			cc, pp, mp := c, p, m.Public
			switch name {
			case "phone":
				pp = wrong
			case "machine-key":
				mp = wrong.Public
			case "machine-id":
				cc.Machine += "x"
			case "route":
				cc.Route += "x"
			case "number":
				cc.Sequence--
			}
			if _, e := Open(cc, pp, mp, wire); e == nil {
				t.Fatal("accepted wrong recipient/context")
			}
		})
	}
}

func TestRejectEveryChangedOrTruncatedByte(t *testing.T) {
	v := vectors(t)[0]
	c, m, p := config(t, v)
	wire := unhex(t, v.Ciphertext)
	for i := range wire {
		bad := bytes.Clone(wire)
		bad[i] ^= 1
		if _, e := Open(c, p, m.Public, bad); e == nil {
			t.Fatalf("changed byte %d accepted", i)
		}
		if _, e := Open(c, p, m.Public, wire[:i]); e == nil {
			t.Fatalf("truncated at %d accepted", i)
		}
	}
}

func TestFreshEphemeralAndBounds(t *testing.T) {
	v := vectors(t)[0]
	c, m, p := config(t, v)
	a, e := Seal(c, m, p.Public, v.Messages)
	if e != nil {
		t.Fatal(e)
	}
	b, e := Seal(c, m, p.Public, v.Messages)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Equal(a[:32], b[:32]) {
		t.Fatal("reused ephemeral")
	}
	c.Sequence = 0
	if _, e = Seal(c, m, p.Public, v.Messages); e == nil {
		t.Fatal("zero sequence accepted")
	}
	c.Sequence = 1
	if _, e = Seal(c, noise.DHKey{}, p.Public, v.Messages); e == nil {
		t.Fatal("bad key accepted")
	}
	if _, e = Seal(c, m, p.Public, nil); e == nil {
		t.Fatal("empty batch accepted")
	}
	c.Machine = "ab"
	c.Route = "c"
	a, _ = c.prologue()
	c.Machine = "a"
	c.Route = "bc"
	b, _ = c.prologue()
	if bytes.Equal(a, b) {
		t.Fatal("ambiguous prologue")
	}
}
