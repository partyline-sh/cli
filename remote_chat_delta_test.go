package main

import (
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestChatSnapshotSendsOnlyNewerMessages(t *testing.T) {
	tail := []chatMessage{{Seq: 10, Text: "a"}, {Seq: 11, Text: "b"}, {Seq: 12, Text: "c"}}
	got := chatSnapshotFor(11, chatRoom{}, tail)
	if got["mode"] != "delta" || len(got["messages"].([]chatMessage)) != 1 || got["messages"].([]chatMessage)[0].Seq != 12 {
		t.Fatalf("delta: %+v", got)
	}
	if got := chatSnapshotFor(12, chatRoom{}, tail); got["mode"] != "delta" || len(got["messages"].([]chatMessage)) != 0 {
		t.Fatalf("up to date: %+v", got)
	}
	// No cursor, too far behind, or a cursor past the end (chat started over): the whole tail.
	for _, after := range []int{0, 5, 40} {
		if got := chatSnapshotFor(after, chatRoom{}, tail); got["mode"] != "full" || len(got["messages"].([]chatMessage)) != 3 {
			t.Fatalf("after %d: %+v", after, got)
		}
	}
	// Exactly one behind the oldest kept message still fits.
	if got := chatSnapshotFor(9, chatRoom{}, tail); got["mode"] != "delta" || len(got["messages"].([]chatMessage)) != 3 {
		t.Fatalf("edge: %+v", got)
	}
}

func TestChatCursorCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	chooseRemoteAccess(t, "chat")
	c := chatCursors{}
	if r := c.command("phone", remote.Message{Type: "chat_cursor", ID: "x", Data: map[string]any{"seq": 7}}); r.Status != "ok" || c["phone"] != 7 {
		t.Fatalf("set: %+v %v", r, c)
	}
	if r := c.command("phone", remote.Message{Type: "chat_cursor", ID: "", Data: map[string]any{"seq": 9}}); r.Status == "ok" || c["phone"] != 7 {
		t.Fatalf("no id must be refused: %+v %v", r, c)
	}
	if r := c.command("phone", remote.Message{Type: "chat_cursor", ID: "y", Data: map[string]any{"seq": -1}}); r.Status == "ok" {
		t.Fatalf("negative refused: %+v", r)
	}
}

// A self-hosted relay has no daily message limit, so the pieces of a large batch go out 25 ms
// apart. The hosted relay keeps the half-second window.
func TestSelfHostedRelayDrainsFragmentsQuickly(t *testing.T) {
	now := time.Now()
	big := remote.Message{Type: "board", Data: strings.Repeat("x", 60000)}
	for _, tc := range []struct {
		name  string
		fast  bool
		count int
		want  time.Duration
	}{
		{"self-hosted", true, 0, drainInterval},
		{"hosted", false, 0, 500 * time.Millisecond},
		{"self-hosted over the hosted budget", true, 60000, time.Second},
	} {
		c := newRemoteChannel()
		c.live.fast, c.count = tc.fast, tc.count
		p := remote.NewPeer(nil, nil)
		p.Queue(big)
		if err := p.Prepare(); err != nil {
			t.Fatal(err)
		}
		if p.Backlog() < 2 {
			t.Fatalf("%s: expected a fragmented batch, got %d pieces", tc.name, p.Backlog())
		}
		c.peers["phone"] = p
		if got := c.interval(now); got != tc.want {
			t.Fatalf("%s: interval %v, want %v", tc.name, got, tc.want)
		}
	}
	// Nothing waiting: the normal window, even when self-hosted.
	c := newRemoteChannel()
	c.live.fast = true
	c.peers["phone"] = remote.NewPeer(nil, nil)
	if got := c.interval(now); got != 500*time.Millisecond {
		t.Fatalf("idle interval %v", got)
	}
}
