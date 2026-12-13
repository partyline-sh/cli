// Package mailbox implements the opt-in stored-message wire format and private
// durable Mac outbox. It never enables delivery or stores keys.
package mailbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

const (
	MaxCiphertext = 32 * 1024
	MaxPlaintext  = 8 * 1024 * 1024
	MaxParts      = 4096
	maxInteger    = 1<<53 - 1 // JSON integers must also be exact in JavaScript.
)

type Part struct {
	Index  int    `json:"index"`
	Total  int    `json:"total"`
	SHA256 string `json:"sha256"`
}

type Message struct {
	Alert        bool   `json:"-"` // local collection hint; never part of the encrypted wire format
	Origin       string `json:"-"` // where the text came from, for Included; kept beside the delivery, never sent
	V            int    `json:"v"`
	Conversation string `json:"conversation"`
	ID           string `json:"id"`
	Rev          uint64 `json:"rev"`
	At           string `json:"at"`
	Kind         string `json:"kind"`
	Engine       string `json:"engine,omitempty"`
	Title        string `json:"title,omitempty"`
	Text         string `json:"text"`
	Part         *Part  `json:"part,omitempty"`
}

func (m Message) Validate() error {
	if m.V != 1 || m.Conversation == "" || m.ID == "" || m.At == "" || m.Rev > maxInteger ||
		(m.Kind != "chat" && m.Kind != "user" && m.Kind != "agent" && m.Kind != "gap") {
		return errors.New("mailbox: invalid message")
	}
	for _, s := range []string{m.Conversation, m.ID, m.At, m.Kind, m.Engine, m.Title, m.Text} {
		if !utf8.ValidString(s) || len(s) > MaxPlaintext {
			return errors.New("mailbox: invalid string")
		}
	}
	if p := m.Part; p != nil {
		if p.Index < 1 || p.Total < 2 || p.Total > MaxParts || p.Index > p.Total || len(p.SHA256) != 64 {
			return errors.New("mailbox: invalid part")
		}
		for _, c := range p.SHA256 {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return errors.New("mailbox: invalid digest")
			}
		}
	}
	return nil
}

func encode(messages []Message) ([]byte, error) {
	if len(messages) == 0 {
		return nil, errors.New("mailbox: empty batch")
	}
	for _, m := range messages {
		if err := m.Validate(); err != nil {
			return nil, err
		}
	}
	b, err := json.Marshal(messages)
	if len(b) > MaxPlaintext {
		return nil, errors.New("mailbox: oversized batch")
	}
	return b, err
}

func decode(b []byte) ([]Message, error) {
	if !utf8.Valid(b) || !validEscapes(b) {
		return nil, errors.New("mailbox: invalid UTF-8")
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, errors.New("mailbox: invalid JSON")
	}
	for _, row := range rows {
		for key, value := range row {
			switch key {
			case "v", "conversation", "id", "rev", "at", "kind", "text", "engine", "title", "part":
			default:
				return nil, errors.New("mailbox: unknown field")
			}
			if bytes.Equal(value, []byte("null")) {
				return nil, errors.New("mailbox: null field")
			}
		}
		if raw, ok := row["part"]; ok {
			var part map[string]json.RawMessage
			if err := json.Unmarshal(raw, &part); err != nil {
				return nil, errors.New("mailbox: invalid part")
			}
			for key, value := range part {
				if (key != "index" && key != "total" && key != "sha256") || bytes.Equal(value, []byte("null")) {
					return nil, errors.New("mailbox: invalid part field")
				}
			}
		}
		for _, key := range []string{"v", "conversation", "id", "rev", "at", "kind", "text"} {
			if v, ok := row[key]; !ok || string(v) == "null" {
				return nil, errors.New("mailbox: missing field")
			}
		}
	}
	var messages []Message
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&messages); err != nil {
		return nil, errors.New("mailbox: invalid messages")
	}
	_, err := encode(messages)
	return messages, err
}
