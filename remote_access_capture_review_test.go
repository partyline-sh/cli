package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneLiveCursorMoveRetainsLease(t *testing.T) {
	tmuxTestServer(t, "ptln-review-live-cursor")
	_, phone := remoteInputFixture(t)
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "--", "bash", "--noprofile", "--norc", "-i").Output()
	if err != nil {
		t.Fatal(err)
	}
	pane := strings.TrimSpace(string(out))
	chooseRemotePane(t, pane)
	store := &liveStore{}
	now := time.Now()
	opened := store.command(phone, remote.Message{Type: "live_open", ID: "open", Pane: pane}, now)
	if opened.Status != "ok" {
		t.Fatal(opened)
	}
	token := opened.Data.(map[string]any)["token"].(string)
	meta, err := tmuxCmd("display-message", "-p", "-t", pane, liveScreenFormat).Output()
	if err != nil {
		t.Fatal(err)
	}
	first := strings.TrimSpace(string(meta))
	fields := strings.Split(first, "|")
	fields[3] = "7"
	moved := strings.Join(fields, "|")
	calls := 0
	// Exercise the real parser with cursor metadata changing across a capture.
	store.capture = func(string) (liveScreen, error) {
		calls++
		if calls == 1 {
			return parseLiveScreen([]byte(first + "\nframe\n" + moved + "\n"))
		}
		return parseLiveScreen([]byte(moved + "\nframe\n" + moved + "\n"))
	}
	if frame := store.collect(phone, now, 0); frame != nil || store.sessions[phone] == nil {
		t.Fatal(frame)
	}
	frame := store.collect(phone, now.Add(time.Second), 0)
	if frame == nil || frame.Type != "live_screen" || frame.ID != token || frame.Data.(liveScreen).X != 7 {
		t.Fatal(frame)
	}
	if err := updateRemoteInclusions(func([]string) []string { return nil }); err != nil {
		t.Fatal(err)
	}
	// A real ownership refusal terminates the server lease and is emitted once.
	store.capture = captureLiveScreen
	frame = store.collect(phone, now.Add(2*time.Second), 0)
	if frame == nil || frame.Status != "refused" || frame.ID != token || store.sessions[phone] != nil {
		t.Fatal(frame)
	}
	if frame := store.collect(phone, now.Add(3*time.Second), 0); frame != nil {
		t.Fatal(frame)
	}
}

func TestPhoneCaptureProbesOncePerSide(t *testing.T) {
	tmuxTestServer(t, "ptln-review-capture-probes")
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", contractorSession(), "--", "bash", "--noprofile", "--norc", "-i").Output()
	if err != nil {
		t.Fatal(err)
	}
	pane := strings.TrimSpace(string(out))
	c := &contractor{ID: "abc001", State: "running", Parent: "codex:owner", Pane: pane, Window: windowOf(t, pane)}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	if err := tmuxCmd("rename-window", "-t", c.Window, c.ID).Run(); err != nil {
		t.Fatal(err)
	}
	chooseRemoteAccess(t, "loops", "codex:owner")
	pid, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	count := 0
	readAgentProcesses = func(string) ([]agentProcess, error) {
		count++
		return parseAgentProcesses(fmt.Sprintf("%s 0 1 1 Sun Nov 1 12:00:00 2026 bash\n", strings.TrimSpace(string(pid)))), nil
	}
	for _, read := range []func() error{
		func() error { _, err := remoteSnapshot(pane, "focus"); return err },
		func() error { _, err := captureLiveScreen(pane); return err },
	} {
		count = 0
		if err := read(); err != nil {
			t.Fatal(err)
		}
		if count != 2 {
			t.Fatal("expected one process lookup before and after capture", count)
		}
	}
	_, phone := remoteInputFixture(t)
	store := &liveStore{}
	now := time.Now()
	opened := store.command(phone, remote.Message{Type: "live_open", ID: "known-owner", Pane: pane}, now)
	if opened.Status != "ok" {
		t.Fatal(opened)
	}
	count = 0
	frame := store.collect(phone, now, 0)
	if frame == nil || frame.Type != "live_screen" || frame.ID != opened.Data.(map[string]any)["token"] {
		t.Fatal(frame)
	}
	if count != 2 {
		t.Fatal("live frame process probes", count)
	}

	call := phoneAccessWire(t, phone)
	call(remote.Message{Type: "sub", ID: "pane", Pane: pane, Mode: "focus"})
	count = 0
	call()
	// One lease check plus the before/after capture pair; no duplicate callback check.
	if count != 3 {
		t.Fatal("channel pane process probes", count)
	}

}
