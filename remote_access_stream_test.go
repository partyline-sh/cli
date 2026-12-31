package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"partyline.sh/partyline/internal/remote"
	"partyline.sh/partyline/internal/terminalstream"
)

// TestHelperRemoteAccessCommand is `ptln remote access …` in a process of its own: the command
// a person runs in another terminal while a phone is connected.
func TestHelperRemoteAccessCommand(t *testing.T) {
	args := os.Getenv("PTLN_TEST_ACCESS_ARGS")
	if args == "" {
		return
	}
	if err := remoteAccess(strings.Fields(args), os.Stdout); err != nil {
		t.Fatal(err)
	}
}

func runAccessCommandInAnotherProcess(t *testing.T, args string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestHelperRemoteAccessCommand$")
	cmd.Env = append(os.Environ(), "PTLN_TEST_ACCESS_ARGS="+args)
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "Phone access") {
		t.Fatal(err, string(out))
	}
}

// A stream is open on two included sessions and part of a large snapshot is still waiting to be
// sent when access to one is turned off by the command in another process. Nothing of that
// session is sent afterwards, its subscription is ended and answered once, and the other
// session on the same connection keeps streaming.
func TestTurningAccessOffStopsAnOpenStream(t *testing.T) {
	tmuxTestServer(t, "ptln-stream-off")
	_, phone := remoteInputFixture(t)
	fill := func(key, marker string) string {
		pane := openTagged(t, Spec{Engine: "codex", Key: key, Argv: []string{"sleep", "60"}})
		if b, err := tmuxCmd("resize-window", "-t", windowOf(t, pane), "-x", "400", "-y", "150").CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
		// Random text does not compress, so one screen is several pieces on the wire.
		script := "import os,binascii,time;print('" + marker + "');print(binascii.hexlify(os.urandom(28000)).decode());time.sleep(120)"
		if b, err := tmuxCmd("respawn-pane", "-k", "-t", pane, "python3", "-c", script).CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if b, _ := tmuxCmd("capture-pane", "-p", "-t", pane).Output(); strings.Contains(string(b), marker) && len(b) > 50000 {
				return pane
			}
			if time.Now().After(deadline) {
				t.Fatal("stand-in screen not drawn")
			}
		}
	}
	off, on := fill("off", "ALPHA-MARKER"), fill("on", "BRAVO-MARKER")
	chooseRemoteAccess(t, "codex:off", "codex:on")
	phoneAccessWire(t, phone)
	plain := phoneWirePlain[phone]

	// read decodes one batch: its whole messages, and any complete transfer of fragments.
	type frame = map[string]any
	transfers := map[float64][]string{}
	var firstTransfer float64
	read := func(raw []byte) (messages []frame, fragments []float64) {
		var batch []frame
		if len(raw) == 0 {
			return nil, nil
		}
		if err := json.Unmarshal(raw, &batch); err != nil {
			t.Fatal(err, string(raw))
		}
		for _, m := range batch {
			if m["type"] != "fragment" {
				messages = append(messages, m)
				continue
			}
			id := m["id"].(float64)
			fragments = append(fragments, id)
			transfers[id] = append(transfers[id], m["data"].(string))
			if len(transfers[id]) == int(m["parts"].(float64)) {
				var whole []byte
				for _, part := range transfers[id] {
					b, _ := base64.StdEncoding.DecodeString(part)
					whole = append(whole, b...)
				}
				var inner []frame
				if err := json.Unmarshal(whole, &inner); err != nil {
					t.Fatal(err)
				}
				messages = append(messages, inner...)
			}
		}
		return messages, fragments
	}
	screen := func(m frame) string {
		raw, err := base64.StdEncoding.DecodeString(m["data"].(string))
		if err != nil {
			t.Fatal(err)
		}
		dec, _ := zstd.NewReader(nil)
		defer dec.Close()
		text, err := dec.DecodeAll(raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}

	plain() // the handshake reply
	_, fragments := read(plain(remote.Message{Type: "sub", ID: "a", Pane: off, Mode: "focus"}, remote.Message{Type: "sub", ID: "b", Pane: on, Mode: "focus"}))
	if len(fragments) != 1 {
		t.Fatal("fixture: the snapshots were not left waiting in pieces", fragments)
	}
	firstTransfer = fragments[0]

	runAccessCommandInAnotherProcess(t, "off codex:off")

	refusals, reset, streamed := 0, false, false
	for i := 0; i < 40; i++ {
		messages, fragments := read(plain())
		for _, id := range fragments {
			if id == firstTransfer {
				t.Fatal("a piece prepared before access was turned off was sent after it")
			}
		}
		for _, m := range messages {
			switch {
			case m["type"] == "reset":
				reset = true
			case m["type"] == "sub_result" && m["pane"] == off:
				refusals++
				if m["status"] != "refused" || m["reason"] != "session "+off+" refused: phone access is off for this session; inspect with ptln remote access" {
					t.Fatal(m)
				}
			case m["type"] == "out" && m["pane"] == off:
				t.Fatal("the session that was turned off was sent")
			case m["type"] == "out" && m["pane"] == on:
				text := screen(m)
				if strings.Contains(text, "ALPHA-MARKER") || !strings.Contains(text, "BRAVO-MARKER") {
					t.Fatal("wrong screen under the included session")
				}
				streamed = true
			case m["type"] == "sessions":
				if raw, _ := json.Marshal(m); strings.Contains(string(raw), off+"\"") {
					t.Fatal("the session list still names the pane", string(raw))
				}
			}
		}
	}
	if refusals != 1 || !reset || !streamed {
		t.Fatal("refusals", refusals, "reset", reset, "the other session streamed", streamed)
	}
	// The other session goes on streaming: new output arrives on the same connection.
	if b, err := tmuxCmd("respawn-pane", "-k", "-t", on, "sh", "-c", "echo CHARLIE-MARKER; sleep 60").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	for i := 0; ; i++ {
		messages, _ := read(plain())
		found := false
		for _, m := range messages {
			found = found || m["type"] == "out" && m["pane"] == on && strings.Contains(screen(m), "CHARLIE-MARKER")
		}
		if found {
			break
		}
		if i > 60 {
			t.Fatal("the included session stopped streaming")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A message typed from the phone is pasted at once and its Enter follows a moment later. When
// access is turned off in between, the Enter is not sent.
func TestPhoneDelayedEnterIsNotSentAfterAccessOff(t *testing.T) {
	tmuxTestServer(t, "ptln-stream-enter")
	store, phone := remoteInputFixture(t)
	pane, read := remoteInputRecorder(t, true)
	id := remotePaneID(pane)
	wait := remoteSubmitWait
	t.Cleanup(func() { store.workers.Wait(); remoteSubmitWait = wait })
	turnedOff := false
	remoteSubmitWait = func(time.Duration) {
		if !turnedOff {
			turnedOff = true
			runAccessCommandInAnotherProcess(t, "off "+id)
		}
	}
	r := store.handleAsync(phone, remote.Message{Type: "input", ID: "typed", Pane: pane, Kind: "text", Data: "draft text"}, time.Now())
	if r.Status != "pending" {
		t.Fatal(r)
	}
	store.workers.Wait()
	results := store.drain(phone)
	if len(results) != 1 || results[0].Status != "refused" || !strings.Contains(results[0].Reason, "phone access is off for this session") || strings.Contains(results[0].Reason, id) {
		t.Fatal(results)
	}
	time.Sleep(200 * time.Millisecond)
	if typed := string(read()); !strings.Contains(typed, "draft text") || strings.ContainsAny(typed, "\r\n") {
		t.Fatalf("typed %q", typed)
	}
}

// Terminal output is sent outside the batch, so the decision is made for every frame: once the
// terminal is no longer included its output is not sent, and the phone is told once.
func TestPhoneTerminalFrameIsDecidedPerFrame(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PARTYLINE_TMUX_SOCKET", "ptln-stream-term-frame-unused")
	_, phone := remoteInputFixture(t)
	chooseRemoteAccess(t, "phone:abc")
	phoneAccessWire(t, phone)
	frame := phoneWireFrame[phone]
	output := func(seq uint64) terminalstream.Event {
		return terminalstream.Event{Owner: phone, Message: remote.Message{Type: "term_output", ID: "epoch", Pane: "abc", Revision: seq, Data: "c2VjcmV0IG91dHB1dA=="}}
	}
	if got := frame(output(1)); len(got) != 1 || got[0].Type != "term_output" || got[0].Data != "c2VjcmV0IG91dHB1dA==" {
		t.Fatal("an included terminal's output was not sent", got)
	}
	if err := remoteAccess([]string{"off", "phone:abc"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	got := frame(output(2))
	if len(got) != 1 || got[0].Type != "term_exit" || got[0].Data != nil || got[0].Reason != "terminal refused: phone access is off for this session; inspect with ptln remote access" {
		t.Fatal(got)
	}
	for _, event := range []terminalstream.Event{output(3), {Owner: phone, Message: remote.Message{Type: "term_input_ack", ID: "epoch", Pane: "abc", Revision: 1}}} {
		if got := frame(event); got != nil {
			t.Fatal("sent after the terminal was turned off", got)
		}
	}
}

// A queued live screen that was dropped before it was sent is sent again, even when the screen
// has not changed since.
func TestPhoneLiveScreenIsResentAfterItWasDropped(t *testing.T) {
	tmuxTestServer(t, "ptln-stream-live-forget")
	_, route := remoteInputFixture(t)
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "-x", "80", "-y", "24", "--", "bash", "--noprofile", "--norc", "-i").CombinedOutput()
	if err != nil {
		t.Fatalf("shell: %v %s", err, out)
	}
	pane := strings.TrimSpace(string(out))
	tagTmuxPane(pane, Spec{Label: "live", Argv: []string{"bash"}})
	chooseRemotePane(t, pane)
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, _, err = livePaneState(pane); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	store := &liveStore{}
	now := time.Now()
	if opened := store.command(route, remote.Message{Type: "live_open", ID: "open", Pane: pane}, now); opened.Status != "ok" {
		t.Fatal(opened)
	}
	// Collect until the screen has settled: the same screen is not sent twice.
	settled := false
	for i := 1; i < 12 && !settled; i++ {
		now = now.Add(2 * time.Second)
		settled = store.collect(route, now, 0) == nil
	}
	if !settled {
		t.Fatal("fixture: the screen keeps changing")
	}
	store.forget(route)
	if screen := store.collect(route, now.Add(2*time.Second), 0); screen == nil || screen.Type != "live_screen" {
		t.Fatal("the dropped screen was not sent again", screen)
	}
}

// A tmux that has stopped answering cannot hold a pane write, and with it the settings lock
// that turning access off needs, for longer than the write's deadline.
func TestPaneWriteGivesUpOnAStuckTmux(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte("#!/bin/sh\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	old := remoteWriteTimeout
	t.Cleanup(func() { remoteWriteTimeout = old })
	remoteWriteTimeout = 200 * time.Millisecond
	started := time.Now()
	err := withSettingsLock(func() error { return tmuxWrite(strings.NewReader("text"), "load-buffer", "-b", "x", "--", "-") })
	if err == nil || err.Error() != "tmux did not answer in time" || time.Since(started) > 5*time.Second {
		t.Fatal(err, time.Since(started))
	}
	// The lock is free again: access can be turned off.
	done := make(chan error, 1)
	go func() { done <- withSettingsLock(func() error { return nil }) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the settings lock is still held")
	}
}
