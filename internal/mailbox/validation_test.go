package mailbox

import (
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func TestUnicodeAndSchema(t *testing.T) {
	for _, text := range []string{`"\ud800"`, `"\udfff"`, `"\ud800x"`, `"\udc00\ud800"`} {
		if validEscapes([]byte(text)) {
			t.Fatal("accepted unpaired surrogate", text)
		}
	}
	for _, text := range []string{`"\ud83d\udc4b"`, `"\\ud800"`, `"👋"`} {
		if !validEscapes([]byte(text)) {
			t.Fatal("rejected valid Unicode", text)
		}
	}
	for _, extra := range []string{`,"engine":null`, `,"extra":true`, `,"part":{"index":1,"total":2,"sha256":"` + strings.Repeat("0", 64) + `","extra":1}`} {
		b := []byte(`[{"v":1,"conversation":"chat","id":"x","rev":0,"at":"x","kind":"chat","text":"x"` + extra + `}]`)
		if _, err := decode(b); err == nil {
			t.Fatal("invalid schema accepted")
		}
	}
}

func TestErrorsDoNotExposePlaintext(t *testing.T) {
	v := vectors(t)[0]
	c, m, p := config(t, v)
	secret := "private message text"
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	for _, plain := range []string{secret, `[{"` + secret + `":true}]`} {
		h, err := handshake(c, m, p.Public, true, nil)
		if err != nil {
			t.Fatal(err)
		}
		wire, _, _, err := h.WriteMessage(nil, enc.EncodeAll([]byte(plain), nil))
		if err != nil {
			t.Fatal(err)
		}
		_, err = Open(c, p, m.Public, wire)
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("unsafe parser error")
		}
	}
}

func TestStreamedExpansionLimit(t *testing.T) {
	v := vectors(t)[0]
	c, m, p := config(t, v)
	bomb := []byte{0x28, 0xb5, 0x2f, 0xfd, 0, 0x50}
	for i := 0; i < 65; i++ {
		header := 131072*8 + 2
		if i == 64 {
			header++
		}
		bomb = append(bomb, byte(header), byte(header>>8), byte(header>>16), 'A')
	}
	h, _ := handshake(c, m, p.Public, true, nil)
	wire, _, _, err := h.WriteMessage(nil, bomb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(c, p, m.Public, wire); err == nil {
		t.Fatal("expansion limit ignored")
	}
}
