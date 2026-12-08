package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/flynn/noise"
	"partyline.sh/partyline/internal/mailbox"
)

// A session posts to the room, which is on for the phone, and then its repository is declared a
// boundary. From then on its messages, the earlier ones included, reach neither the phone (the
// mailbox and the live replay) nor another session (unread delivery and history). So does a
// message whose sender cannot be told. Other members' messages before and after still arrive,
// and the person's own view of the room is what it was.
func TestChatFromABoundarySessionStopsEverywhere(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-boundary-chat-unused")
	inside, outside := resolveDir(t.TempDir()), resolveDir(t.TempDir())
	if err := withChatLock(func(r *chatRoom) error {
		r.Members = []chatMember{{Key: "k-in", Name: "#1 claude", Engine: "claude"}, {Key: "k-out", Name: "#2 claude", Engine: "claude"}, {Key: "k-late", Name: "#3 codex", Engine: "codex"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	prevDirs := chatSelfDirs
	t.Cleanup(func() { chatSelfDirs = prevDirs })
	from := func(key, dir, text string) {
		t.Helper()
		chatSelfDirs = func() []string { return []string{dir} }
		if err := chatSendFrom([]string{key}, text); err != nil {
			t.Fatal(err)
		}
	}
	const secret, unknown = "the tenants table has a billing_key column", "a message from before folders were recorded"
	post(t, chatMessage{From: "you", Name: "you", Text: "where are we?"}) // 1
	from("k-out", outside, "the build is green")                          // 2
	from("k-in", inside, secret)                                          // 3
	post(t, chatMessage{From: "k-gone", Name: "#9 codex", Text: unknown}) // 4: no folder recorded
	from("k-out", outside, "and the docs are updated")                    // 5
	chooseRemoteAccess(t, "chat")

	phones := []mailbox.Recipient{{Route: "phone", Mailbox: true, Enabled: true}}
	machine, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	phone, _ := noise.DH25519.GenerateKeypair(rand.Reader)
	collect := func() {
		t.Helper()
		o := newRemoteOutbox()
		defer o.Close()
		if _, err := collectMailboxSource(o, mailboxSource{Path: chatLogPath(), Engine: "chat", ID: "chat"}, phones, time.Now(), mailboxCollectBudget); err != nil {
			t.Fatal(err)
		}
	}
	send := func() string { // seals what is queued and accepts each in order: a hole fails here
		t.Helper()
		o := newRemoteOutbox()
		defer o.Close()
		batch, err := o.Batch("mac", "phone", machine, phone.Public)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range batch {
			messages, err := mailbox.Open(mailbox.Context{Machine: "mac", Route: "phone", Sequence: e.Sequence}, phone, machine.Public, e.Ciphertext)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, messages[0].ID)
			if err := o.Accept("phone", e.Sequence); err != nil {
				t.Fatal("the queue has a hole at", e.Sequence, err)
			}
		}
		return strings.Join(ids, " ")
	}
	replay := func() string {
		t.Helper()
		data, err := remoteSnapshot("chat", "focus")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(data)
		if strings.Contains(string(raw), inside) || strings.Contains(string(raw), outside) || strings.Contains(string(raw), `"dir"`) {
			t.Fatalf("the replay carries a sender's folder: %s", raw)
		}
		return string(raw)
	}
	history := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := chatRecall(args, &out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), inside) || strings.Contains(out.String(), `"dir"`) {
			t.Fatalf("history carries a sender's folder: %s", out.String())
		}
		return out.String()
	}

	// Before the boundary everything is in the queue, the replay and the history.
	collect()
	if got := replay(); !strings.Contains(got, secret) || !strings.Contains(got, unknown) || !strings.Contains(history("--limit", "50"), secret) {
		t.Fatal("before the boundary the room is read whole")
	}

	var said bytes.Buffer
	if err := boundaryCmd([]string{"add", inside, "--engines", "claude", "--models", "acme/secure-*"}, nil, &said); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(said.String(), "Phone mailbox: 2 queued messages removed for good (1 queued by an older version of partyline, which did not record the folder its text came from: every such message, in any conversation, is removed once a boundary exists; 1 from inside a boundary, or from a conversation not turned on for the phone). 0 already sealed for sending (in flight) will still arrive.\n") {
		t.Fatalf("declaring the boundary said:\n%s", said.String())
	}

	// The phone: the queue has no gap where the two were, and the replay leaves them out.
	if got := send(); got != "1 2 5" {
		t.Fatalf("the phone's mailbox was sent %q", got)
	}
	from("k-out", outside, "shipping it") // 6
	collect()
	if got := send(); got != "6" {
		t.Fatalf("a message after the boundary: %q", got)
	}
	for name, text := range map[string]string{"the replay": replay(), "history": history("--limit", "50"), "history as JSON": history("--limit", "50", "--json"), "a search of history": history("--search", "billing_key")} {
		if strings.Contains(text, secret) || strings.Contains(text, unknown) {
			t.Errorf("%s still has a withheld message:\n%s", name, text)
		}
		if name != "a search of history" && (!strings.Contains(text, "the build is green") || !strings.Contains(text, "and the docs are updated") || !strings.Contains(text, "shipping it")) {
			t.Errorf("%s lost another member's messages:\n%s", name, text)
		}
	}
	// Another session that reads for the first time after the declaration.
	chatSelfDirs = func() []string { return []string{outside} }
	for name, got := range map[string]string{"read": chatReadFor([]string{"k-late"}), "the Stop hook": stop(t, "k-out", listening)} {
		if strings.Contains(got, secret) || strings.Contains(got, unknown) || strings.Contains(got, inside) {
			t.Errorf("%s handed over a withheld message:\n%s", name, got)
		}
		if !strings.Contains(got, "where are we?") {
			t.Errorf("%s lost the person's message:\n%s", name, got)
		}
	}
	room := loadChatRoom()
	if late := room.member("k-late"); late.Read != 6 {
		t.Errorf("the late reader's mark is %d, want the last message", late.Read)
	}
	// The person's own view reads the log as it is.
	if msgs := readChat(); len(msgs) != 6 || msgs[2].Text != secret || msgs[3].Text != unknown {
		t.Errorf("the room's own log changed: %+v", msgs)
	}
}
