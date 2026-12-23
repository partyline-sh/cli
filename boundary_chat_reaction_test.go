package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// A reaction names the sender of the message it reacts to, so it goes only where that message
// goes: withheld from other sessions, history and the phone's mailbox once the sender's folder
// is in a boundary. A reaction to an outside message still goes.
func TestReactionToAWithheldMessageIsWithheld(t *testing.T) {
	inside, outside, here := offChatRoom(t)
	declareBoundaries(t)
	here(inside)
	if err := chatSendFrom([]string{"k-in"}, "the schema is in db/schema.sql"); err != nil { // 1
		t.Fatal(err)
	}
	here(outside)
	if err := chatSendFrom([]string{"k-out"}, "the build is green"); err != nil { // 2
		t.Fatal(err)
	}
	for _, seq := range []string{"#1", "#2"} {
		if err := withChatLock(func(r *chatRoom) error { return chatReactLocked(r, []string{seq, "👍"}) }); err != nil {
			t.Fatal(err)
		}
	}
	declareBoundaries(t, boundary{Path: inside, Engines: []string{"claude"}, Models: []string{"*"}})
	var others []string
	for _, m := range chatForOthers(readChat()) {
		others = append(others, m.Text)
	}
	if got := strings.Join(others, "|"); got != "the build is green|Reacted 👍 to #2 (#2 claude)" {
		t.Fatalf("other sessions are handed %q", got)
	}
	// Read from the middle of the log, as a replay may: the reaction alone is still withheld.
	if got := chatForOthers(readChat()[2:]); len(got) != 1 || got[0].ReactionTo != 2 {
		t.Fatalf("a reaction read without its message: %+v", got)
	}
	// The phone's mailbox: a reaction takes the origin of what it reacts to.
	for _, m := range readChat() {
		if m.ReactionTo == 0 {
			continue
		}
		msgs, err := mailboxCollectMessages(mailboxSource{Engine: "chat", ID: "chat"}, reactionLine(t, m), 0, m.At)
		if err != nil || len(msgs) != 1 {
			t.Fatal(msgs, err)
		}
		ok, err := remoteOriginOutside(msgs[0].Origin)
		if want := m.ReactionTo == 2; err != nil || ok != want {
			t.Errorf("the reaction to #%d is sent: %v (%v), want %v", m.ReactionTo, ok, err, want)
		}
	}
}

// Loops are refused inside a boundary; what is queued for a boundary repository's loop is not
// handed to a session.
func TestLoopInboxIsNotDeliveredInsideABoundary(t *testing.T) {
	inside, outside := offFixture(t)
	for _, c := range []struct{ id, repo, want string }{{"in-run", inside, ""}, {"out-run", outside, "check failed"}} {
		r := &loopRun{ID: c.id, Repo: c.repo}
		if err := loopPost(c.id, "check failed"); err != nil {
			t.Fatal(err)
		}
		if got := loopDelivery(r); !strings.Contains(got, c.want) || (c.want == "" && got != "") {
			t.Errorf("%s: delivered %q", c.repo, got)
		}
	}
}

func reactionLine(t *testing.T, m chatMessage) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
