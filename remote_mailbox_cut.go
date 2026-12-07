package main

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Size is the original byte count (the physical record for oversized lines).
func mailboxCut(text string, limit int, size int64) string {
	if size <= int64(limit) {
		return text
	}
	if len(text) > limit {
		text = text[:limit]
	}
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text + fmt.Sprintf("\n[message cut: %d MB]", (size+(1<<20)-1)/(1<<20))
}

// Complete a bounded JSON prefix for the existing transcript parser. A partial
// text string is retained; missing fields never become evidence of a message.
func mailboxCompletePrefix(b []byte) []byte {
	b = append([]byte(nil), b...)
	var stack []byte
	quoted, escape := false, false
	start := 0
	for i, c := range b {
		if quoted {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted, start = true, i
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if len(stack) == 0 || stack[len(stack)-1] != c {
				return nil
			}
			stack = stack[:len(stack)-1]
		}
	}
	if quoted {
		// A prefix can end inside a UTF-8 rune or JSON escape.
		for attempts := 0; len(b) > start; attempts++ {
			if attempts == 12 {
				return nil
			}
			candidate := append(append([]byte(nil), b[start:]...), '"')
			if json.Valid(candidate) && utf8.Valid(candidate) {
				break
			}
			b = b[:len(b)-1]
		}
		b = append(b, '"')
	}
	for i := len(stack) - 1; i >= 0; i-- {
		b = append(b, stack[i])
	}
	if !json.Valid(b) {
		return nil
	}
	return b
}
