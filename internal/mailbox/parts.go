package mailbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Split returns independently sealable messages in text order. The conservative
// JSON budget also fits a raw zstd frame, independent of compression ratio.
func Split(m Message) ([]Message, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if m.Part != nil {
		return nil, errors.New("mailbox: already split")
	}
	if b, err := encode([]Message{m}); err == nil && len(b) <= 32000 {
		return []Message{m}, nil
	}
	text := m.Text
	m.Part = &Part{Index: MaxParts, Total: MaxParts, SHA256: digest(text)}
	var out []Message
	for len(text) > 0 {
		lo, hi := 0, min(len(text), 32000)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			m.Text = text[:mid]
			b, _ := json.Marshal([]Message{m})
			if len(b) <= 32000 {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		// The boundary is before a rune, not before its last continuation byte.
		for lo > 0 && lo < len(text) && !utf8.RuneStart(text[lo]) {
			lo--
		}
		if lo == 0 || len(out) == MaxParts {
			return nil, errors.New("mailbox: message cannot be split")
		}
		m.Text = text[:lo]
		copyPart := *m.Part
		m.Part = &copyPart
		out = append(out, m)
		text = text[lo:]
	}
	if len(out) < 2 {
		return nil, errors.New("mailbox: metadata too large")
	}
	for i := range out {
		out[i].Part.Index = i + 1
		out[i].Part.Total = len(out)
	}
	return out, nil
}

// Join requires every part exactly once in order. It never returns partial text.
func Join(parts []Message) (Message, error) {
	if len(parts) == 0 {
		return Message{}, errors.New("mailbox: missing parts")
	}
	first := parts[0]
	if err := first.Validate(); err != nil {
		return Message{}, err
	}
	if first.Part == nil {
		if len(parts) != 1 {
			return Message{}, errors.New("mailbox: unexpected parts")
		}
		return first, nil
	}
	if first.Part.Total != len(parts) {
		return Message{}, errors.New("mailbox: missing parts")
	}
	base := first
	base.Part = nil
	base.Text = ""
	var text strings.Builder
	for i, m := range parts {
		if err := m.Validate(); err != nil {
			return Message{}, err
		}
		p := m.Part
		if p == nil || p.Index != i+1 || p.Total != len(parts) || p.SHA256 != first.Part.SHA256 {
			return Message{}, errors.New("mailbox: mismatched parts")
		}
		m.Part = nil
		chunk := m.Text
		m.Text = ""
		if m != base || text.Len()+len(chunk) > MaxPlaintext {
			return Message{}, errors.New("mailbox: mismatched message")
		}
		text.WriteString(chunk)
	}
	base.Text = text.String()
	if digest(base.Text) != first.Part.SHA256 {
		return Message{}, errors.New("mailbox: truncated or changed text")
	}
	return base, nil
}
