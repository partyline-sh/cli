package remote

import (
	"errors"
	"time"
)

var zeroTime time.Time

// remember keeps what a command asked for, without its payload, so its result can be judged
// again before it is sent.
func (p *Peer) remember(m Message) {
	if m.ID == "" {
		return
	}
	if p.requests == nil {
		p.requests = map[string]Message{}
	}
	if _, known := p.requests[m.ID]; !known {
		p.requestOrder = append(p.requestOrder, m.ID)
		if len(p.requestOrder) > 1024 {
			delete(p.requests, p.requestOrder[0])
			p.requestOrder = p.requestOrder[1:]
		}
	}
	r := Message{Type: m.Type, ID: m.ID, Pane: m.Pane, Target: m.Target}
	if m.Type == "session_open" || m.Type == "term_open" {
		r.Data = m.Data // names the session, carries no text
	}
	p.requests[m.ID] = r
}

// Enforce applies the access decision as it is NOW to everything this peer still holds, and is
// called before a transmission when that decision may have changed. A check made when a request
// arrived is not enough: screens are collected, results are queued and prepared pieces wait
// here without any new request from the phone.
//
//   - Every subscription is decided again; one that is refused is ended and answered once.
//   - Queued snapshots are dropped, whatever their topic: lists and boards were built under
//     the old decision too. Subscriptions that remain are collected afresh.
//   - Pieces already prepared but not yet encrypted are dropped. If part of that transfer was
//     sent, the phone is told to discard it; messages that are not snapshots are queued again.
//   - Each queued command result is decided again and replaced by its refusal if refused.
//
// Nothing already encrypted is held back here: Flush encrypts one piece and hands it over.
func (p *Peer) Enforce() {
	var ended []Message
	for key := range p.leases {
		if p.TopicAccess == nil {
			break
		}
		if err := p.TopicAccess(key); err != nil {
			var temporary interface{ Temporary() bool }
			if errors.As(err, &temporary) && temporary.Temporary() {
				continue // cannot be decided just now: nothing of it is queued below, and Collect asks again
			}
			ended = append(ended, Message{Type: "sub_result", Pane: key, Status: "refused", Reason: err.Error()})
			delete(p.leases, key)
		}
	}
	for _, l := range p.leases {
		l.previous, l.sent = "", zeroTime
	}
	held := p.pending
	if len(p.wire) > 0 {
		held = append(append([]Message{}, p.wireSource...), p.pending...)
		if p.fragmented && p.wireSent > 0 {
			held = append([]Message{{Type: "reset"}}, held...)
		}
		p.wire, p.wireSource, p.wireSent = nil, nil, 0
	}
	p.pending = nil
	for _, m := range held {
		switch {
		case m.Type == "hello" || m.Type == "budget" || m.Type == "reset":
			p.pending = append(p.pending, m)
		case m.ID != "" && m.Status != "": // a command result too large for a control frame
			p.pending = append(p.pending, p.judge(m))
		}
	}
	for i, m := range p.control {
		p.control[i] = p.judge(m)
	}
	p.control = append(p.control, ended...)
}

func (p *Peer) judge(result Message) Message {
	// A result with no data says only that something was done or refused.
	if p.ResultAccess == nil || result.Status == "refused" || result.Data == nil {
		return result
	}
	if err := p.ResultAccess(p.requests[result.ID], result); err != nil {
		return Message{Type: result.Type, ID: result.ID, Pane: result.Pane, Status: "refused", Reason: err.Error()}
	}
	return result
}

// answerWaiting reports whether a command result with this id is still queued for the phone.
func (p *Peer) answerWaiting(id string) bool {
	for _, queue := range [][]Message{p.control, p.pending, p.wireSource} {
		for _, m := range queue {
			if m.ID == id && m.Status != "" {
				return true
			}
		}
	}
	return false
}
