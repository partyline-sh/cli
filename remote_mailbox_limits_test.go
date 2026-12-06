package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func TestMailboxCollectHugeMessagesAcrossRestart(t *testing.T) {
	for _, engine := range []string{"claude", "codex", "chat"} {
		t.Run(engine, func(t *testing.T) {
			s, o, now := collectFixture(t)
			s.Engine = engine
			if engine == "chat" {
				s.ID = "chat"
			} else {
				s.ID = engine + ":session"
			}
			at := now.Format(time.RFC3339Nano)
			prefix := fmt.Sprintf(`{"uuid":"huge","timestamp":%q,"message":{"role":"assistant","content":"`, at)
			suffix := "\"}}\n"
			if engine == "codex" {
				prefix = fmt.Sprintf(`{"timestamp":%q,"type":"response_item","payload":{"id":"huge","type":"message","role":"assistant","content":[{"type":"output_text","text":"`, at)
				suffix = "\"}]}}\n"
			}
			if engine == "chat" {
				prefix = fmt.Sprintf(`{"seq":1,"at":%q,"text":"`, at)
				suffix = "\"}\n"
			}
			f, err := os.OpenFile(s.Path, os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.WriteString(prefix); err != nil {
				t.Fatal(err)
			}
			block := bytes.Repeat([]byte("x"), 1<<20)
			for i := 0; i < 21; i++ {
				if _, err = f.Write(block); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = f.WriteString(suffix); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
			if used := collectRun(t, o, s, now, mailboxCollectBudget); used != mailboxCollectBudget {
				t.Fatal(used)
			}
			if n, _ := o.Backlog(); n != 0 {
				t.Fatal("unfinished oversized record queued")
			}
			raw, _ := o.CollectState(s.Path)
			if len(raw) > 200*1024 {
				t.Fatal("unbounded persisted prefix", len(raw))
			}
			o.Close()
			o = mailbox.NewOutbox(relayDir())
			defer o.Close()
			collectRun(t, o, s, now, mailboxCollectBudget)
			got := collectSaved(t)
			var text strings.Builder
			for _, m := range got {
				text.WriteString(m.Text)
			}
			if len(got) == 0 || !strings.HasSuffix(text.String(), "[message cut: 22 MB]") || text.Len() > 64*1024+64 {
				t.Fatal("missing bounded message", text.Len())
			}
			n, _ := o.Backlog()
			// Crash after Queue but before the final skip checkpoint.
			if err := o.CollectSave(s.Path, raw, s.ID, ""); err != nil {
				t.Fatal(err)
			}
			collectRun(t, o, s, now, mailboxCollectBudget)
			if after, _ := o.Backlog(); after != n {
				t.Fatal("restart duplicated huge message")
			}
		})
	}
}

func TestMailboxCollectTextCapAndHarness(t *testing.T) {
	s, _, now := collectFixture(t)
	text := strings.Repeat("é", 700000)
	got, err := mailboxCollectMessages(s, []byte(collectRow("one", now.Format(time.RFC3339Nano), text)), 0, now)
	if err != nil || len(got) != 1 || len(got[0].Text) > 1<<20+64 || !strings.HasSuffix(got[0].Text, "[message cut: 2 MB]") {
		t.Fatal("text cap", err)
	}
	for _, row := range []string{
		`{"type":"user","message":{"role":"user","content":"This session is being continued from a previous conversation that ran out of context. summary"}}`,
		`{"isMeta":true,"message":{"role":"user","content":"injected"}}`,
		`{"promptSource":"system","message":{"role":"user","content":"injected"}}`,
		`{"message":{"role":"system","content":"system"}}`,
	} {
		got, err := mailboxCollectMessages(s, []byte(row), 0, now)
		if err != nil || len(got) != 0 {
			t.Fatal("harness queued", err)
		}
	}
	s.Engine = "codex"
	for _, text := range []string{"<user_instructions>policy</user_instructions>", "<environment_context>env</environment_context>", "# AGENTS.md instructions\npolicy"} {
		b, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": text}}}})
		got, err := mailboxCollectMessages(s, b, 0, now)
		if err != nil || len(got) != 0 {
			t.Fatal("context queued", err)
		}
	}
}

func TestMailboxCollectPartialLongHeadDoesNotRewrite(t *testing.T) {
	s, o, now := collectFixture(t)
	prefix := `{"uuid":"one","message":{"role":"assistant","content":"` + strings.Repeat("x", 100000)
	collectWrite(t, s.Path, prefix, false)
	collectRun(t, o, s, now, mailboxCollectBudget)
	collectWrite(t, s.Path, strings.Repeat("x", 100000)+"\"}}\n", true)
	collectRun(t, o, s, now, mailboxCollectBudget)
	got := collectSaved(t)
	for _, m := range got {
		if m.Kind == "gap" {
			t.Fatal("partial first line counted as rewrite")
		}
	}
	if len(got) == 0 {
		t.Fatal("completed first message lost")
	}
}
