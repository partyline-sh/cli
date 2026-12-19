package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
	"partyline.sh/partyline/internal/mailbox"
)

// pushAlertFixture is a phone with delivery and a push registration, a relay that accepts every
// upload and a push service that counts what it is sent. alerts accepts what is queued and returns
// how many alerts have been sent so far; each call is two minutes after the last, past the limit
// of one alert a minute for a conversation. Nothing here leaves the process.
func pushAlertFixture(t *testing.T) (o *mailbox.Outbox, phones []mailbox.Recipient, alerts func() int) {
	t.Helper()
	c, p, _, o := mailboxSendFixture(t, 0)
	p.PushHandle, p.PushSecret = "h", "s"
	if err := saveDeliveryPhones([]remotePhone{p}); err != nil {
		t.Fatal(err)
	}
	if err := writeSettings(loopSettings{RemotePushAddress: "https://push.test/send", RemoteIncluded: []string{"loops"}}); err != nil {
		t.Fatal(err)
	}
	old := pushHTTP
	t.Cleanup(func() { pushHTTP = old })
	calls := 0
	pushHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return mailboxResponse(200, `{}`) })}
	relayHTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return mailboxResponse(200, `{"high":100000}`) })
	at := time.Now().UTC()
	return o, []mailbox.Recipient{{Route: p.ID, Mailbox: true, Enabled: true}}, func() int {
		t.Helper()
		if err := sendMailboxRound(context.Background(), c, "token", o); err != nil {
			t.Fatal(err)
		}
		at = at.Add(2 * time.Minute)
		sendRemotePushRound(context.Background(), o, at)
		return calls
	}
}

const (
	alertRowQuestion = `{"type":"assistant","uuid":"question","message":{"role":"assistant","content":[{"type":"tool_use","name":"AskUserQuestion","input":{"questions":[]}}]}}`
	alertRowTurn     = `{"type":"assistant","uuid":"turn","message":{"role":"assistant","stop_reason":"end_turn","content":"done"}}`
	alertRowCodex    = `{"type":"response_item","payload":{"type":"message","id":"final","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"done"}]}}`
)

// alertRows is whether each kind of row would alert under the saved settings.
func alertRows(t *testing.T) map[string]bool {
	t.Helper()
	mention, _ := json.Marshal(chatMessage{Seq: 1, At: time.Now(), From: "agent", Text: "@you: ready"})
	got := map[string]bool{alertLoop: loopAlertMessage(&loopRun{ID: "abcdef"}, "failed", time.Now()).Alert, alertJob: jobsBlockedMessage(jobs.Run{ID: "abcdef", JobID: "local:/r#j"}, "/r", true, time.Now()).Alert}
	for kind, row := range map[string]struct{ engine, row string }{
		alertQuestion: {"claude", alertRowQuestion}, alertTurn: {"claude", alertRowTurn}, "codex turn": {"codex", alertRowCodex}, alertMention: {"chat", string(mention)},
	} {
		messages, err := mailboxCollectMessages(mailboxSource{Engine: row.engine, ID: row.engine + ":s"}, []byte(row.row), 0, time.Now())
		if err != nil || len(messages) != 1 {
			t.Fatalf("%s: the row must reach the mailbox whatever alerts: %v %v", kind, messages, err)
		}
		got[kind] = messages[0].Alert
	}
	if got["codex turn"] != got[alertTurn] {
		t.Fatal("codex and claude turn ends disagree", got)
	}
	delete(got, "codex turn")
	return got
}

func alertSource(t *testing.T, o *mailbox.Outbox, phones []mailbox.Recipient, id string, rows ...string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(rows, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := collectMailboxSource(o, mailboxSource{Path: path, Engine: "claude", ID: "claude:" + id}, phones, time.Now().UTC(), mailboxCollectBudget); err != nil {
		t.Fatal(err)
	}
}

// With nothing chosen, a finished turn sends no alert; a question, a failed loop and a mention do.
func TestPushAlertKindsDefault(t *testing.T) {
	o, phones, alerts := pushAlertFixture(t)
	if got := alertRows(t); got[alertTurn] || !got[alertQuestion] || !got[alertLoop] || !got[alertMention] {
		t.Fatal(got)
	}
	// Claude records the end of a turn on its own row: that boundary must not alert either.
	alertSource(t, o, phones, "turn", strings.TrimSpace(collectRow("reply", time.Now().UTC().Format(time.RFC3339Nano), "final reply")), alertRowTurn, `{"type":"system","subtype":"turn_duration"}`)
	if n, err := o.Backlog(); err != nil || n != 2 {
		t.Fatal("turn rows not queued", n, err)
	}
	if n := alerts(); n != 0 {
		t.Fatal("a finished turn alerted by default", n)
	}
	alertSource(t, o, phones, "question", alertRowQuestion)
	if n := alerts(); n != 1 {
		t.Fatal("question", n)
	}
	r := testLoopRun(t, t.TempDir())
	if err := r.set(loopFailed, "6 rounds without passing", "failed", nil); err != nil {
		t.Fatal(err)
	}
	if n := alerts(); n != 2 {
		t.Fatal("loop failure", n)
	}
	row, _ := json.Marshal(chatMessage{Seq: 7, At: time.Now(), From: "agent", Text: "ready", To: []string{"you"}})
	messages, err := mailboxCollectMessages(mailboxSource{Engine: "chat"}, row, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = o.Queue(messages, phones, nil); err != nil {
		t.Fatal(err)
	}
	if n := alerts(); n != 3 {
		t.Fatal("mention", n)
	}
}

func TestPushAlertKindsSetting(t *testing.T) {
	for raw, want := range map[string]string{
		"": "question loop mention job", "null": "question loop mention job", `"turn"`: "question loop mention job", `{"turn":true}`: "question loop mention job",
		"[]": "", `["turn"]`: "turn", `["turn","later-kind","loop"]`: "loop turn", `["later-kind"]`: "",
	} {
		var got []string
		on := pushAlertKinds([]byte(raw))
		for _, known := range pushAlertList {
			if on[known.Kind] {
				got = append(got, known.Kind)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %v, want %s", raw, got, want)
		}
	}
	o, phones, alerts := pushAlertFixture(t)
	set := func(args ...string) {
		t.Helper()
		if err := remoteAlerts(args, &bytes.Buffer{}); err != nil {
			t.Fatal(args, err)
		}
	}
	all := []string{alertQuestion, alertLoop, alertMention, alertTurn, alertJob}
	for _, kind := range all {
		set(append([]string{"off"}, all...)...)
		set("on", kind)
		for k, alert := range alertRows(t) {
			if alert != (k == kind) {
				t.Errorf("only %s on: %s alert is %v", kind, k, alert)
			}
		}
		set(append([]string{"on"}, all...)...)
		set("off", kind)
		for k, alert := range alertRows(t) {
			if alert != (k != kind) {
				t.Errorf("only %s off: %s alert is %v", kind, k, alert)
			}
		}
	}
	// An empty list is no alerts, not the default; the messages are still queued.
	set(append([]string{"off"}, all...)...)
	if b, _ := os.ReadFile(settingsPath()); !strings.Contains(string(b), `"remote_push_alerts": []`) {
		t.Fatal(string(b))
	}
	for k, alert := range alertRows(t) {
		if alert {
			t.Error("empty list alerted for", k)
		}
	}
	alertSource(t, o, phones, "quiet", alertRowQuestion, alertRowTurn, `{"type":"system","subtype":"turn_duration"}`)
	r := testLoopRun(t, t.TempDir())
	if err := r.set(loopFailed, "failed", "failed", nil); err != nil {
		t.Fatal(err)
	}
	if n, err := o.Backlog(); err != nil || n != 3 {
		t.Fatal("messages must still be queued", n, err)
	}
	if n := alerts(); n != 0 {
		t.Fatal("alerted with every kind off", n)
	}
	// Turned on, the turn boundary alerts again.
	set("on", alertTurn)
	alertSource(t, o, phones, "loud", alertRowTurn, `{"type":"system","subtype":"turn_duration"}`)
	if n := alerts(); n != 1 {
		t.Fatal("turn on", n)
	}
	// An unknown kind is refused and nothing is written, even beside a known one.
	before, _ := os.ReadFile(settingsPath())
	for _, args := range [][]string{{"on", "everything"}, {"off", alertTurn, "Turn"}, {"on", ""}} {
		if err := remoteAlerts(args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "unknown alert kind") {
			t.Fatal(args, err)
		}
	}
	if after, _ := os.ReadFile(settingsPath()); !bytes.Equal(before, after) {
		t.Fatal("a refused kind changed the settings")
	}
}
