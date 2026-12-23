package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestChatReactionDelivery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := withChatLock(func(r *chatRoom) error {
		r.Stopped = true
		r.AgentRun = 5
		_, err := postLocked(r, chatMessage{From: "author", Name: "#3 claude", To: []string{"reader"}, Text: "Review"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"👩🏽‍💻", "🇨🇦", "1️⃣", "❤️"} {
		for i := 0; i < 2; i++ {
			if err := chatSendPerson("/react #1 " + s); err != nil {
				t.Fatal(err)
			}
		}
	}
	msgs := readChat()
	if len(msgs) != 5 {
		t.Fatal(msgs)
	}
	for _, m := range msgs[1:] {
		if m.ReactionTo != 1 || m.From != "you" || !strings.Contains(m.Text, m.Emoji) || !strings.Contains(m.Text, "#1") {
			t.Fatal(m)
		}
	}
	raw, err := json.Marshal(msgs[1])
	if err != nil {
		t.Fatal(err)
	}
	saved, err := mailboxCollectMessages(mailboxSource{Engine: "chat"}, raw, 0, time.Now())
	if err != nil || len(saved) != 1 || saved[0].Title != "Reaction to #1" || !strings.Contains(saved[0].Text, "👩🏽‍💻") {
		t.Fatal(saved, err)
	}
	if text := chatDeliveryText(chatMember{Name: "#3 claude"}, msgs[1:2], &chatRoom{}); !strings.Contains(text, "you: Reacted 👩🏽‍💻 to #1") {
		t.Fatal(text)
	}
	for _, k := range []string{"reader", "author", "outside"} {
		got := unreadFor(msgs, chatMember{Key: k, Read: 1})
		if (k == "outside" && len(got) != 0) || (k != "outside" && len(got) != 4) {
			t.Fatal(k, got)
		}
	}
	if r := loadChatRoom(); !r.Stopped || r.AgentRun != 6 {
		t.Fatal(r)
	}
	for _, line := range []string{"/react #1 👌🤞", "/react #9 ❤️", "/react #1 \x1b"} {
		if err := chatSendPerson(line); err == nil {
			t.Fatal(line)
		}
	}
}
func TestChatEmojiEditing(t *testing.T) {
	for _, glyph := range []string{"👩🏽‍💻", "🇨🇦", "1️⃣", "❤️"} {
		in := newChatInput(nil)
		in.handle([]byte(pasteStart))
		for _, b := range []byte(glyph) {
			in.handle([]byte{b})
		}
		in.handle([]byte(pasteEnd))
		if in.ed.String() != glyph {
			t.Fatalf("paste %q: %q", glyph, in.ed.String())
		}
		_, _, col := in.layout(40)
		if col != len([]rune(chatPrompt))+2 {
			t.Fatalf("cursor for %s at %d", glyph, col)
		}
		in.ed.Left()
		if in.ed.cur != 0 {
			t.Fatal(in.ed.cur)
		}
		in.ed.Delete()
		if in.ed.String() != "" {
			t.Fatal(in.ed.String())
		}
		in.ed.Set("a" + glyph)
		in.ed.Backspace()
		if in.ed.String() != "a" {
			t.Fatal(in.ed.String())
		}
	}
}
