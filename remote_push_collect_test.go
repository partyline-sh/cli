package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"partyline.sh/partyline/internal/mailbox"
)

func TestPushCollectorTurnBoundaryAfterReplyAcceptance(t *testing.T) {
	c, p, _, o := mailboxSendFixture(t, 0)
	p.PushHandle, p.PushSecret = "h", "s"
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	// A finished turn alerts only when the person has turned that kind on.
	if err := writeSettings(loopSettings{RemotePushAddress: "https://push.test/send", RemotePushAlerts: []byte(`["turn"]`)}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(collectRow("native-reply", now.Format(time.RFC3339Nano), "final reply")), 0600); err != nil {
		t.Fatal(err)
	}
	s := mailboxSource{Path: path, Engine: "claude", ID: "claude:session"}
	collect := func() {
		t.Helper()
		if _, err := collectMailboxSource(o, s, []mailbox.Recipient{{Route: p.ID, Mailbox: true, Enabled: true}}, now, mailboxCollectBudget); err != nil {
			t.Fatal(err)
		}
	}
	old := pushHTTP
	t.Cleanup(func() { pushHTTP = old })
	calls := 0
	pushHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return mailboxResponse(200, `{}`) })}
	relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return mailboxResponse(200, `{"high":100}`) })
	collect()
	if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
		t.Fatal(err)
	}
	sendRemotePushRound(context.Background(), o, now)
	if calls != 0 {
		t.Fatal("assistant row alone is not proof of completion")
	}
	collectWrite(t, path, "{\"type\":\"system\",\"subtype\":\"turn_duration\"}\n", true)
	collect()
	sendRemotePushRound(context.Background(), o, now)
	if calls != 1 {
		t.Fatal("boundary after acceptance failed", calls)
	}
	collect()
	sendRemotePushRound(context.Background(), o, now.Add(2*time.Minute))
	if calls != 1 {
		t.Fatal("duplicate boundary alerted", calls)
	}
}

func TestPushCollectorToolOnlyQuestions(t *testing.T) {
	for _, engine := range []string{"claude", "codex"} {
		t.Run(engine, func(t *testing.T) {
			c, p, _, o := mailboxSendFixture(t, 0)
			p.PushHandle, p.PushSecret = "h", "s"
			if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
				t.Fatal(err)
			}
			if err := writeSettings(loopSettings{RemotePushAddress: "https://push.test/send"}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			row := `{"type":"assistant","uuid":"question","message":{"role":"assistant","content":[{"type":"tool_use","name":"AskUserQuestion","input":{"questions":[]}}]}}`
			if engine == "codex" {
				row = `{"type":"response_item","payload":{"type":"function_call","call_id":"question","name":"request_user_input","arguments":"{}"}}`
			}
			path := filepath.Join(t.TempDir(), "question.jsonl")
			if err := os.WriteFile(path, []byte(row+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			source := mailboxSource{Path: path, Engine: engine, ID: engine + ":question"}
			collect := func() {
				t.Helper()
				if _, err := collectMailboxSource(o, source, []mailbox.Recipient{{Route: p.ID, Mailbox: true, Enabled: true}}, now, mailboxCollectBudget); err != nil {
					t.Fatal(err)
				}
			}
			old := pushHTTP
			t.Cleanup(func() { pushHTTP = old })
			calls := 0
			pushHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				return mailboxResponse(200, "{}")
			})}
			relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return mailboxResponse(200, `{"high":100}`)
			})
			collect()
			if n, err := o.Backlog(); err != nil || n != 1 {
				t.Fatal("question not queued", n, err)
			}
			sendRemotePushRound(context.Background(), o, now)
			if calls != 0 {
				t.Fatal("question alerted before acceptance")
			}
			if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
				t.Fatal(err)
			}
			sendRemotePushRound(context.Background(), o, now)
			if calls != 1 {
				t.Fatal("question did not alert", calls)
			}
			collect()
			o.Close()
			sendRemotePushRound(context.Background(), o, now.Add(2*time.Minute))
			if calls != 1 {
				t.Fatal("question replay alerted", calls)
			}
		})
	}
}
