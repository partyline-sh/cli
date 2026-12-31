//go:build !windows

package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

const clipboardDrag = "\x1b[<0;3;4M\x1b[<32;14;4M\x1b[<0;14;4m"

func clipboardOSC(text, end string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + end
}

func TestDesktopClipboardSelectionSplitAtEveryByte(t *testing.T) {
	for _, end := range []string{"\a", "\x1b\\"} {
		sequence := "before" + clipboardOSC("copied 界\nsecond line", end) + "after"
		for split := 0; split <= len(sequence); split++ {
			gate := &desktopClipboardGesture{}
			for _, b := range []byte(clipboardDrag) {
				gate.observe([]byte{b})
			}
			var output bytes.Buffer
			var copied []string
			writer := &desktopClipboardOutput{output: &output, gesture: gate, copyText: func(text string) (bool, error) {
				copied = append(copied, text)
				return true, nil
			}}
			for _, part := range []string{sequence[:split], sequence[split:]} {
				if _, err := writer.Write([]byte(part)); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Flush(); err != nil {
				t.Fatal(err)
			}
			if len(copied) != 1 || copied[0] != "copied 界\nsecond line" || output.String() != "beforeafter" {
				t.Fatalf("split %d: clipboard or terminal stream differs", split)
			}
		}
	}
}

func TestDesktopClipboardRequiresFreshUnpastedDrag(t *testing.T) {
	for _, input := range []string{"", "\x1b[<0;3;4M\x1b[<0;3;4m", "\x1b[<2;3;4M\x1b[<34;14;4M\x1b[<2;14;4m", pasteStart + clipboardDrag + pasteEnd} {
		gate := &desktopClipboardGesture{}
		gate.observe([]byte(input))
		var output bytes.Buffer
		writer := &desktopClipboardOutput{output: &output, gesture: gate, copyText: func(string) (bool, error) { t.Fatal("unsolicited clipboard write"); return false, nil }}
		sequence := clipboardOSC("fixture", "\a")
		_, _ = writer.Write([]byte(sequence))
		_ = writer.Flush()
		if output.String() != sequence {
			t.Fatal("terminal fallback changed")
		}
	}
	now := time.Now()
	gate := &desktopClipboardGesture{now: func() time.Time { return now }}
	gate.observe([]byte("\x1b[<0;3;4M\x1b[<0;14;4m"))
	if !gate.claim() || gate.claim() {
		t.Fatal("coalesced drag did not authorize exactly one copy")
	}
	gate.observe([]byte(clipboardDrag))
	now = now.Add(6 * time.Second)
	if gate.claim() {
		t.Fatal("expired drag authorized a copy")
	}
}

func TestDesktopClipboardQueriesMalformedAndLargeSequencesPassThrough(t *testing.T) {
	for _, sequence := range []string{
		"\x1b]52;c;?\a", "\x1b]52;c;invalid!\a", "\x1b]52;p;Zml4dHVyZQ=\a",
		clipboardOSC("\x00", "\a"), clipboardOSC(string([]byte{0xff}), "\a"),
		clipboardOSC(strings.Repeat("x", desktopClipboardLimit+1), "\a"),
		"\x1b]0;ordinary title\a\x1b[31mhello\x1b[0m", "tail\x1b]52;c;unfinished",
	} {
		gate := &desktopClipboardGesture{}
		gate.observe([]byte(clipboardDrag))
		var output bytes.Buffer
		writer := &desktopClipboardOutput{output: &output, gesture: gate, copyText: func(string) (bool, error) { t.Fatal("unexpected clipboard write"); return false, nil }}
		for start := 0; start < len(sequence); start += 4093 {
			if _, err := writer.Write([]byte(sequence[start:min(start+4093, len(sequence))])); err != nil {
				t.Fatal(err)
			}
		}
		_ = writer.Flush()
		if output.String() != sequence {
			t.Fatal("passthrough bytes differ")
		}
	}
}

func TestDesktopClipboardFailureFallsBackAndCannotReplay(t *testing.T) {
	gate := &desktopClipboardGesture{}
	gate.observe([]byte(clipboardDrag))
	var output bytes.Buffer
	calls, failures := 0, 0
	writer := &desktopClipboardOutput{output: &output, gesture: gate,
		copyText: func(string) (bool, error) { calls++; return false, errors.New("fixture clipboard failure") },
		onError:  func(error) { failures++ },
	}
	sequence := clipboardOSC("fixture", "\a")
	_, _ = writer.Write([]byte(sequence + sequence))
	_ = writer.Flush()
	if calls != 1 || failures != 1 || output.String() != sequence+sequence {
		t.Fatal("failed copy did not preserve fallback or consumed more than one gesture")
	}
}
