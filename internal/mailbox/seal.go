package mailbox

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/flynn/noise"
	"github.com/klauspost/compress/zstd"
	"golang.org/x/crypto/curve25519"
)

// Context is authenticated, never transmitted inside the envelope. Sequence is
// an exact uint64; the queue owns assignment and replay detection, starting at 1.
type Context struct {
	Machine  string
	Route    string
	Sequence uint64
}

func (c Context) prologue() ([]byte, error) {
	b := []byte("partyline-mailbox-v1")
	for _, s := range []string{c.Machine, c.Route} {
		if s == "" || len(s) > 4096 || !utf8.ValidString(s) {
			return nil, errors.New("mailbox: invalid context")
		}
		b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
		b = append(b, s...)
	}
	if c.Sequence == 0 {
		return nil, errors.New("mailbox: invalid sequence")
	}
	return binary.BigEndian.AppendUint64(b, c.Sequence), nil
}

func handshake(c Context, local noise.DHKey, peer []byte, initiator bool, random io.Reader) (*noise.HandshakeState, error) {
	if len(local.Private) != 32 || len(local.Public) != 32 || len(peer) != 32 {
		return nil, errors.New("mailbox: invalid key")
	}
	pub, err := curve25519.X25519(local.Private, curve25519.Basepoint)
	if err != nil || !bytes.Equal(pub, local.Public) {
		return nil, errors.New("mailbox: inconsistent static key")
	}
	prologue, err := c.prologue()
	if err != nil {
		return nil, err
	}
	return noise.NewHandshakeState(noise.Config{
		CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashBLAKE2s),
		Pattern:     noise.HandshakeK, Initiator: initiator, StaticKeypair: local,
		PeerStatic: peer, Prologue: prologue, Random: random,
	})
}

// Seal uses fresh crypto/rand entropy for every one-way handshake.
func Seal(c Context, machine noise.DHKey, phone []byte, messages []Message) ([]byte, error) {
	return seal(c, machine, phone, messages, nil)
}

func seal(c Context, machine noise.DHKey, phone []byte, messages []Message, random io.Reader) ([]byte, error) {
	plain, err := encode(messages)
	if err != nil {
		return nil, err
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	compressed := enc.EncodeAll(plain, nil)
	enc.Close()
	if len(compressed)+48 > MaxCiphertext {
		return nil, errors.New("mailbox: split required")
	}
	h, err := handshake(c, machine, phone, true, random)
	if err != nil {
		return nil, err
	}
	wire, _, _, err := h.WriteMessage(nil, compressed)
	return wire, err
}

func Open(c Context, phone noise.DHKey, machine []byte, ciphertext []byte) ([]Message, error) {
	if len(ciphertext) < 48 || len(ciphertext) > MaxCiphertext {
		return nil, errors.New("mailbox: invalid envelope size")
	}
	h, err := handshake(c, phone, machine, false, nil)
	if err != nil {
		return nil, err
	}
	compressed, _, _, err := h.ReadMessage(nil, ciphertext)
	if err != nil {
		return nil, errors.New("mailbox: authentication failed")
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(MaxPlaintext), zstd.WithDecoderMaxWindow(MaxPlaintext))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	plain, err := dec.DecodeAll(compressed, nil)
	if err != nil || len(plain) > MaxPlaintext {
		return nil, errors.New("mailbox: invalid compressed payload")
	}
	return decode(plain)
}
