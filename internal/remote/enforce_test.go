package remote

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// Everything a peer holds is decided again: subscriptions, queued snapshots, pieces prepared
// but not yet encrypted, and command results.
func TestEnforceAppliesTheDecisionToEverythingQueued(t *testing.T) {
	p, _, _ := channelPeers(t)
	now := time.Now()
	refused := map[string]bool{}
	p.TopicAccess = func(topic string) error {
		if refused[topic] {
			return errors.New(topic + " refused: rule")
		}
		return nil
	}
	p.ResultAccess = func(request, result Message) error {
		if refused[request.Pane] {
			return errors.New(request.Type + " refused: rule")
		}
		return nil
	}
	for _, topic := range []string{"%1", "%2", "sessions"} {
		p.leases[topic] = &lease{until: now.Add(time.Minute), mode: "summary"}
	}
	big := make([]byte, 30000)
	for i := range big {
		big[i] = 'x'
	}
	p.Queue(Message{Type: "hello"})
	if err := p.Collect(now, 0, func(topic, mode string) (any, error) { return topic + string(big), nil }); err != nil {
		t.Fatal(err)
	}
	if err := p.Prepare(); err != nil || len(p.wire) < 2 {
		t.Fatal("fixture: not fragmented", len(p.wire), err)
	}
	if _, err := p.Flush(); err != nil { // one piece of the transfer has gone
		t.Fatal(err)
	}
	p.remember(Message{Type: "terminal_history", ID: "history-1", Pane: "%1", Data: "request payload"})
	p.remember(Message{Type: "terminal_history", ID: "history-2", Pane: "%2"})
	p.control = []Message{
		{Type: "input_result", ID: "history-1", Pane: "%1", Status: "ok", Data: "text of one"},
		{Type: "input_result", ID: "history-2", Pane: "%2", Status: "ok", Data: "text of two"},
		{Type: "input_result", ID: "key", Pane: "%1", Status: "ok"},
	}
	if p.requests["history-1"].Data != nil {
		t.Fatal("a request's payload was kept")
	}

	refused["%1"] = true
	p.Enforce()

	if p.leases["%1"] != nil || p.leases["%2"] == nil || p.leases["sessions"] == nil {
		t.Fatal("leases", p.leases)
	}
	if len(p.wire) != 0 {
		t.Fatal("prepared pieces kept")
	}
	// The phone is told to discard the partial transfer; hello is queued again; no snapshot is.
	if len(p.pending) != 2 || p.pending[0].Type != "reset" || p.pending[1].Type != "hello" {
		t.Fatal(p.pending)
	}
	if got := p.control; len(got) != 4 ||
		got[0].Status != "refused" || got[0].Data != nil || got[0].Reason != "terminal_history refused: rule" ||
		got[1].Data != "text of two" || got[2].Status != "ok" ||
		got[3].Type != "sub_result" || got[3].Pane != "%1" || got[3].Status != "refused" {
		t.Fatal(got)
	}
	// What remains is collected afresh, and the refused topic is never read again.
	read := map[string]bool{}
	if err := p.Collect(now, 0, func(topic, mode string) (any, error) { read[topic] = true; return "fresh", nil }); err != nil {
		t.Fatal(err)
	}
	if read["%1"] || !read["%2"] || !read["sessions"] {
		t.Fatal(read)
	}
}

// A request cannot take over the id of one whose answer is still waiting, to have that answer
// judged against something harmless.
func TestRequestCannotTakeOverAnIDWithAnAnswerWaiting(t *testing.T) {
	p, phone, _ := channelPeers(t)
	var ran []string
	p.Command = func(m Message, _ time.Time) Message {
		ran = append(ran, m.Type)
		return Message{Type: "input_result", ID: m.ID, Pane: m.Pane, Status: "ok", Data: "text of " + m.Pane}
	}
	p.ResultAccess = func(request, result Message) error {
		if request.Type == "transcript_page" {
			return errors.New("transcript_page refused: rule")
		}
		return nil
	}
	send := func(messages ...Message) {
		t.Helper()
		raw, _ := json.Marshal(messages)
		wire, err := phone.Encrypt(nil, nil, raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Read(wire, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	send(Message{Type: "transcript_page", ID: "x", Pane: "%1"})
	send(Message{Type: "push_info", ID: "x"}) // the same id, a different request
	if len(ran) != 1 || len(p.control) != 2 || p.control[1].Status != "refused" || p.control[1].Reason != "request refused: id is still in use by a request being answered" || p.requests["x"].Type != "transcript_page" {
		t.Fatal(ran, p.control)
	}
	p.Enforce()
	if p.control[0].Data != nil || p.control[0].Reason != "transcript_page refused: rule" {
		t.Fatal("the waiting answer escaped its own request", p.control[0])
	}
	// The same request again under its own id is still answered (a retry, or a stream of keys).
	send(Message{Type: "transcript_page", ID: "x", Pane: "%1"})
	if len(ran) != 2 {
		t.Fatal(ran)
	}
}
