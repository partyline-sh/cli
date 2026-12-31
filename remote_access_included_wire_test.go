package main

import (
	"encoding/base64"
	"github.com/klauspost/compress/zstd"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/remote"
)

// Verify payloads through the authenticated production channel, in addition to
// the operation fixtures covering uploads, transcripts, jobs, loops and input.
func TestPhoneIncludedTerminalChannelPayloads(t *testing.T) {
	tmuxTestServer(t, "ptln-review-included-channel")
	_, phone := remoteInputFixture(t)
	pane := openTagged(t, Spec{Engine: "codex", Key: "wire", Argv: []string{"sleep", "60"}})
	chooseRemoteAccess(t, "codex:wire")
	shell := openTagged(t, Spec{Key: "terminal:wire", Argv: []string{"bash"}})
	chooseRemoteAccess(t, "terminal:wire")
	call := phoneAccessWire(t, phone)
	cases := []struct {
		name    string
		msg     remote.Message
		kind    string
		hasData bool
	}{
		{"inventory", remote.Message{Type: "sub", ID: "inventory", Pane: "sessions", Mode: "focus"}, "sessions", true},
		{"screen", remote.Message{Type: "sub", ID: "screen", Pane: pane, Mode: "focus"}, "out", true},
		{"history", remote.Message{Type: "terminal_history", ID: "history", Pane: pane}, "input_result", true},
		{"input", remote.Message{Type: "input", ID: "input", Pane: shell, Kind: "key", Data: "Escape"}, "input_result", false},
		{"live open", remote.Message{Type: "live_open", ID: "live", Pane: shell}, "live_result", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			messages := call(tc.msg)
			found := false
			for _, m := range messages {
				if m.Type != tc.kind || tc.kind == "out" && m.Pane != pane || strings.HasSuffix(tc.kind, "_result") && m.ID != tc.msg.ID {
					continue
				}
				found = true
				if m.Status == "refused" || tc.hasData && m.Data == nil {
					t.Fatal(m)
				}
				if tc.kind == "sessions" {
					rows := m.Data.([]any)
					if len(rows) != 2 {
						t.Fatal(rows)
					}
				}
				if tc.kind == "out" {
					raw, err := base64.StdEncoding.DecodeString(m.Data.(string))
					if err != nil {
						t.Fatal(err)
					}
					dec, err := zstd.NewReader(nil)
					if err != nil {
						t.Fatal(err)
					}
					text, err := dec.DecodeAll(raw, nil)
					dec.Close()
					if err != nil || len(text) == 0 || m.Encoding != "zstd" {
						t.Fatal(string(text), err)
					}
				}
				if tc.name == "history" {
					if _, ok := m.Data.(map[string]any)["ansi"].(string); !ok {
						t.Fatal(m)
					}
				}
				if tc.name == "live open" && m.Data.(map[string]any)["token"] == "" {
					t.Fatal(m)
				}
			}
			if !found {
				t.Fatal("missing response payload", messages)
			}
		})
	}
}
