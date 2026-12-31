//go:build !windows

package main

import (
	"bytes"
	"encoding/base64"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The connected application may copy one selection after a real forwarded drag.
// Unsolicited OSC 52 writes, queries, and pasted mouse escapes do not gain access
// to the native clipboard. They retain the terminal's existing behavior.
type desktopClipboardGesture struct {
	mu               sync.Mutex
	sequence         []byte
	pasting, pressed bool
	moved            bool
	x, y             int
	until            time.Time
	now              func() time.Time
}

func (g *desktopClipboardGesture) clock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

func (g *desktopClipboardGesture) observe(p []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, b := range p {
		if len(g.sequence) == 0 {
			if b == '\x1b' {
				g.sequence = append(g.sequence, b)
			}
			continue
		}
		if len(g.sequence) == 1 && b != '[' {
			g.sequence = g.sequence[:0]
			if b == '\x1b' {
				g.sequence = append(g.sequence, b)
			}
			continue
		}
		g.sequence = append(g.sequence, b)
		if len(g.sequence) > 128 {
			g.sequence = g.sequence[:0]
			continue
		}
		if len(g.sequence) < 3 || b < 0x40 || b > 0x7e {
			continue
		}
		sequence := string(g.sequence)
		g.sequence = g.sequence[:0]
		if sequence == pasteStart {
			g.pasting = true
			g.until = time.Time{}
			g.pressed = false
			continue
		}
		if sequence == pasteEnd {
			g.pasting = false
			continue
		}
		if g.pasting || !strings.HasPrefix(sequence, "\x1b[<") || (b != 'M' && b != 'm') {
			continue
		}
		fields := strings.Split(sequence[3:len(sequence)-1], ";")
		if len(fields) != 3 {
			continue
		}
		button, e1 := strconv.Atoi(fields[0])
		x, e2 := strconv.Atoi(fields[1])
		y, e3 := strconv.Atoi(fields[2])
		if e1 != nil || e2 != nil || e3 != nil || button < 0 || x < 1 || y < 1 || button&64 != 0 {
			continue
		}
		if b == 'm' {
			if g.pressed && (button&3 == 0 || button&3 == 3) && (g.moved || x != g.x || y != g.y) {
				g.until = g.clock().Add(5 * time.Second)
			}
			g.pressed = false
		} else if button&3 == 0 {
			if button&32 != 0 {
				g.moved = g.moved || g.pressed && (x != g.x || y != g.y)
			} else {
				g.pressed, g.moved, g.x, g.y = true, false, x, y
				g.until = time.Time{}
			}
		}
	}
}

func (g *desktopClipboardGesture) claim() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.clock().Before(g.until) {
		return false
	}
	g.until = time.Time{}
	return true
}

type desktopClipboardInput struct {
	output  io.Writer
	gesture *desktopClipboardGesture
}

func (w desktopClipboardInput) Write(p []byte) (int, error) {
	w.gesture.observe(p)
	return w.output.Write(p)
}

const desktopClipboardLimit = 1 << 20

// Buffer only an OSC string, bounded to a 1 MiB text selection. All other bytes
// pass through unchanged, including clipboard queries and unsupported sequences.
type desktopClipboardOutput struct {
	output   io.Writer
	gesture  *desktopClipboardGesture
	copyText func(string) (bool, error)
	onError  func(error)
	pending  []byte
	state    byte // normal, escape, OSC, or oversized OSC passthrough
	lastESC  bool
}

func desktopClipboardWriteAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func (w *desktopClipboardOutput) finishOSC() error {
	sequence := w.pending
	w.pending = nil
	end := len(sequence) - 1 // BEL
	if sequence[end] != '\a' {
		end-- // ST
	}
	body := sequence[2:end]
	if bytes.HasPrefix(body, []byte("52;")) && w.copyText != nil && w.gesture != nil {
		selection, payload, ok := strings.Cut(string(body[3:]), ";")
		if ok && (selection == "" || selection == "c") && len(payload) <= base64.StdEncoding.EncodedLen(desktopClipboardLimit) {
			text, err := base64.StdEncoding.DecodeString(payload)
			if err == nil && len(text) > 0 && len(text) <= desktopClipboardLimit && utf8.Valid(text) && !bytes.ContainsRune(text, 0) && w.gesture.claim() {
				copied, err := w.copyText(string(text))
				if copied {
					return nil
				}
				if err != nil && w.onError != nil {
					w.onError(err)
				}
			}
		}
	}
	return desktopClipboardWriteAll(w.output, sequence)
}

func (w *desktopClipboardOutput) Write(p []byte) (int, error) {
	for i := 0; i < len(p); {
		switch w.state {
		case 0:
			end := bytes.IndexByte(p[i:], '\x1b')
			if end < 0 {
				if err := desktopClipboardWriteAll(w.output, p[i:]); err != nil {
					return i, err
				}
				return len(p), nil
			}
			if err := desktopClipboardWriteAll(w.output, p[i:i+end]); err != nil {
				return i, err
			}
			i += end + 1
			w.pending, w.state = []byte{'\x1b'}, 1
		case 1:
			if p[i] == ']' {
				w.pending = append(w.pending, p[i])
				w.state = 2
				i++
			} else {
				if err := desktopClipboardWriteAll(w.output, w.pending); err != nil {
					return i, err
				}
				w.pending, w.state = nil, 0
			}
		case 2:
			b := p[i]
			i++
			w.pending = append(w.pending, b)
			if b == '\a' || len(w.pending) > 2 && w.pending[len(w.pending)-2] == '\x1b' && b == '\\' {
				w.state = 0
				if err := w.finishOSC(); err != nil {
					return i, err
				}
			} else if len(w.pending) > base64.StdEncoding.EncodedLen(desktopClipboardLimit)+32 {
				if err := desktopClipboardWriteAll(w.output, w.pending); err != nil {
					return i, err
				}
				w.pending, w.state, w.lastESC = nil, 3, b == '\x1b'
			}
		case 3:
			start := i
			for i < len(p) {
				b := p[i]
				i++
				ended := b == '\a' || w.lastESC && b == '\\'
				w.lastESC = b == '\x1b'
				if ended {
					w.state = 0
					break
				}
			}
			if err := desktopClipboardWriteAll(w.output, p[start:i]); err != nil {
				return i, err
			}
		}
	}
	return len(p), nil
}

func (w *desktopClipboardOutput) Flush() error {
	err := desktopClipboardWriteAll(w.output, w.pending)
	w.pending, w.state = nil, 0
	return err
}
