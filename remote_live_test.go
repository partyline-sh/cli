package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

// Input/cursor protocol tests use production captures of controlled stand-ins.
func TestLiveTerminalInputAndCursor(t *testing.T) {
	tmuxTestServer(t, "ptln-test-live-terminal")
	_, route := remoteInputFixture(t)
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "-x", "80", "-y", "24", "--", "bash", "--noprofile", "--norc", "-i").CombinedOutput()
	if err != nil {
		t.Fatalf("shell: %v %s", err, out)
	}
	pane := strings.TrimSpace(string(out))
	tagTmuxPane(pane, Spec{Label: "live test", Argv: []string{"bash"}})
	chooseRemotePane(t, pane)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, _, err = livePaneState(pane); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	store := &liveStore{fast: true, capture: captureLiveScreen}
	opened := store.command(route, remote.Message{Type: "live_open", ID: "open-1", Pane: pane}, time.Now())
	if opened.Status != "ok" {
		t.Fatal(opened)
	}
	token := opened.Data.(map[string]any)["token"].(string)
	repeated := store.command(route, remote.Message{Type: "live_open", ID: "open-1", Pane: pane}, time.Now())
	if repeated.Data.(map[string]any)["token"] != token {
		t.Fatal("open is not idempotent")
	}
	send := func(seq uint64, kind, data string) remote.Message {
		return store.command(route, remote.Message{Type: "live_input", ID: token, Pane: pane, Revision: seq, Kind: kind, Data: data}, time.Now())
	}
	if result := send(1, "text", "echo cursor-probe"); result.Status != "ok" {
		t.Fatal(result)
	}
	if result := send(1, "text", "SHOULD NOT TYPE"); result.Status != "ok" {
		t.Fatal(result)
	}
	time.Sleep(100 * time.Millisecond)
	before, err := captureLiveScreen(pane)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(before.ANSI, "SHOULD NOT TYPE") || !strings.Contains(before.ANSI, "echo cursor-probe") {
		t.Fatal(before.ANSI)
	}
	if result := send(2, "key", "Left"); result.Status != "ok" {
		t.Fatal(result)
	}
	time.Sleep(100 * time.Millisecond)
	after, err := captureLiveScreen(pane)
	if err != nil {
		t.Fatal(err)
	}
	if after.ANSI != before.ANSI || after.X != before.X-1 {
		t.Fatalf("cursor-only change lost: before=%+v after=%+v", before, after)
	}
	// A write counts as echoed once liveSettle has passed since it was written. collect is given
	// its clock, so the two sides of that moment are asked for exactly: reading the wall clock
	// here failed whenever the captures above took longer than the settle time.
	written := store.sessions[route].written
	frame := store.collect(route, written.Add(liveSettle/2), 0)
	if frame == nil || frame.Data.(liveScreen).Accepted != 2 || frame.Data.(liveScreen).Echo >= 2 {
		t.Fatal("write accepted as echo", frame)
	}
	frame = store.collect(route, written.Add(liveSettle+100*time.Millisecond), 0)
	if frame == nil || frame.Data.(liveScreen).Echo != 2 {
		t.Fatal("settled echo missing", frame)
	}
	// Literal control bytes cannot execute a command through the text branch.
	if result := send(3, "text", "\r"); result.Status != "refused" || store.sessions[route] != nil {
		t.Fatal("control text accepted", result)
	}
	if result := send(3, "text", "lost"); result.Status != "refused" {
		t.Fatal("closed stream resumed")
	}
	b, _ := os.ReadFile(filepath.Join(relayDir(), "events.jsonl"))
	if strings.Contains(string(b), "cursor-probe") || strings.Contains(string(b), "size") {
		t.Fatalf("typing leaked into audit: %s", b)
	}
}

func TestLiveTerminalScopeAndOrder(t *testing.T) {
	tmuxTestServer(t, "ptln-test-live-scope")
	_, route := remoteInputFixture(t)
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "--", "bash", "--noprofile", "--norc", "-i").Output()
	if err != nil {
		t.Fatal(err)
	}
	pane := strings.TrimSpace(string(out))
	chooseRemotePane(t, pane)
	time.Sleep(100 * time.Millisecond)
	tagTmuxPane(pane, Spec{Engine: "codex", Argv: []string{"codex"}})
	chooseRemotePane(t, pane)
	s := &liveStore{fast: true, capture: captureLiveScreen}
	open := func() remote.Message {
		return s.command(route, remote.Message{Type: "live_open", ID: "open", Pane: pane}, time.Now())
	}
	if open().Status != "refused" {
		t.Fatal("agent pane accepted")
	}
	tagTmuxPane(pane, Spec{Argv: []string{"bash"}})
	chooseRemotePane(t, pane)
	opened := open()
	if opened.Status != "ok" {
		t.Fatal(opened)
	}
	token := opened.Data.(map[string]any)["token"].(string)
	// A different authorized phone cannot interleave typing in the same pane.
	second := "22334455667788990011223344556677"
	b, _ := json.Marshal([]remotePhone{{ID: route}, {ID: second}})
	if err = os.WriteFile(filepath.Join(relayDir(), "phones.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if result := s.command(second, remote.Message{Type: "live_open", ID: "other", Pane: pane}, time.Now()); result.Status != "refused" {
		t.Fatal("second writer accepted")
	}
	if result := s.command(route, remote.Message{Type: "live_input", ID: token, Pane: pane, Revision: 2, Kind: "text", Data: "gap"}, time.Now()); result.Status != "refused" || s.sessions[route] != nil {
		t.Fatal("gap did not close", result)
	}
	opened = open()
	token = opened.Data.(map[string]any)["token"].(string)
	// Changing the pane's declared engine invalidates an existing token as well.
	tagTmuxPane(pane, Spec{Engine: "claude", Argv: []string{"claude"}})
	chooseRemotePane(t, pane)
	if result := s.command(route, remote.Message{Type: "live_input", ID: token, Pane: pane, Revision: 1, Kind: "text", Data: "agent"}, time.Now()); result.Status != "refused" {
		t.Fatal("scope change accepted")
	}
}

func TestLiveTerminalChildOutputAndInterrupt(t *testing.T) {
	tmuxTestServer(t, "ptln-test-live-child")
	_, route := remoteInputFixture(t)
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "--", "bash", "--noprofile", "--norc", "-i").Output()
	if err != nil {
		t.Fatal(err)
	}
	pane := strings.TrimSpace(string(out))
	chooseRemotePane(t, pane)
	time.Sleep(100 * time.Millisecond)
	s := &liveStore{fast: true, capture: captureLiveScreen}
	opened := s.command(route, remote.Message{Type: "live_open", ID: "child", Pane: pane}, time.Now())
	if opened.Status != "ok" {
		t.Fatal(opened)
	}
	token := opened.Data.(map[string]any)["token"].(string)
	send := func(seq uint64, kind, data string) remote.Message {
		return s.command(route, remote.Message{Type: "live_input", ID: token, Pane: pane, Revision: seq, Kind: kind, Data: data}, time.Now())
	}
	if r := send(1, "text", "sleep 20"); r.Status != "ok" {
		t.Fatal(r)
	}
	if r := send(2, "key", "Enter"); r.Status != "ok" {
		t.Fatal(r)
	}
	time.Sleep(100 * time.Millisecond)
	frame := s.collect(route, time.Now(), 0)
	if frame == nil || frame.Data.(liveScreen).Typing || frame.Data.(liveScreen).Foreground != "sleep" {
		t.Fatal("child output did not remain available", frame)
	}
	if r := send(3, "key", "C-c"); r.Status != "ok" {
		t.Fatal("cannot interrupt child", r)
	}
	time.Sleep(100 * time.Millisecond)
	frame = s.collect(route, time.Now(), 0)
	if frame == nil || !frame.Data.(liveScreen).Typing {
		t.Fatal("shell did not regain typing", frame)
	}
	// Revocation is checked for each burst, rather than only at live_open.
	if err = os.WriteFile(filepath.Join(relayDir(), "phones.json"), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := send(4, "text", "revoked"); r.Status != "refused" || s.sessions[route] != nil {
		t.Fatal("revoked live writer survived", r)
	}
}

func TestLiveCadenceRequiresPrivateRelay(t *testing.T) {
	now := time.Now()
	s := liveStore{sessions: map[string]*liveTerminal{"phone": {until: now.Add(time.Minute), written: now}}}
	if got := s.interval(now, 0); got != 500*time.Millisecond {
		t.Fatalf("hosted cadence %v", got)
	}
	s.fast = true
	if got := s.interval(now, 0); got != 75*time.Millisecond {
		t.Fatalf("private cadence %v", got)
	}
	if got := s.interval(now, 80000); got != 5*time.Second {
		t.Fatalf("budget cadence %v", got)
	}
}

// Exercise the actual tmux foreground name and live input path without a network
// dependency: an executable named ssh behaves as a local terminal echo program.
func TestLiveTerminalSSHForeground(t *testing.T) {
	tmuxTestServer(t, "ptln-test-live-ssh")
	_, route := remoteInputFixture(t)
	dir := t.TempDir()
	ssh := filepath.Join(dir, "ssh")
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte(`package main
import("io";"os")
func main(){io.Copy(os.Stdout,os.Stdin)}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", ssh, source).CombinedOutput(); err != nil {
		t.Fatalf("build terminal fixture: %v %s", err, out)
	}
	// Two words, so tmux starts the program itself. One word goes through the default shell, and
	// a shell that does not exec its last command (dash) stays the pane's foreground.
	out, err := tmuxCmd("new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "--", ssh, "-").CombinedOutput()
	if err != nil {
		t.Fatalf("terminal: %v %s", err, out)
	}
	pane := strings.TrimSpace(string(out))
	tagTmuxPane(pane, Spec{Label: "Terminal", Argv: []string{"ssh"}})
	chooseRemotePane(t, pane)
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, foreground, err := livePaneState(pane)
		if err == nil && foreground == "ssh" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("foreground=%q err=%v", foreground, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	s := &liveStore{capture: captureLiveScreen}
	opened := s.command(route, remote.Message{Type: "live_open", ID: "ssh-open", Pane: pane}, time.Now())
	if opened.Status != "ok" {
		t.Fatal(opened)
	}
	token := opened.Data.(map[string]any)["token"].(string)
	result := s.command(route, remote.Message{Type: "live_input", ID: token, Pane: pane, Revision: 1, Kind: "text", Data: "ssh-input-probe"}, time.Now())
	if result.Status != "ok" {
		t.Fatal(result)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		frame := s.collect(route, time.Now(), 0)
		if frame != nil {
			screen := frame.Data.(liveScreen)
			if screen.Typing && strings.Contains(screen.ANSI, "ssh-input-probe") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("SSH terminal did not display accepted input")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, foreground := range []string{"ssh", "mosh", "mosh-client"} {
		if !liveForeground[foreground] {
			t.Fatalf("%s input blocked", foreground)
		}
	}
}
