package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"partyline.sh/partyline/internal/remote"
)

func TestPhoneReviewOwnershipRefusals(t *testing.T) {
	tmuxTestServer(t, "ptln-review-ownership")
	pane := openTagged(t, Spec{Key: "terminal:chosen", Argv: []string{"bash"}})
	chooseRemoteAccess(t, "terminal:chosen")
	// The excluded stand-in exits before any phone observation; its output remains.
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho excluded-final-output\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if b, err := tmuxCmd("respawn-pane", "-k", "-t", pane, "sh", "-c", shellQuote(bin)+"; exec bash --noprofile --norc -i").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	deadline := time.Now().Add(time.Second)
	for {
		b, _ := tmuxCmd("capture-pane", "-p", "-t", pane).Output()
		if strings.Contains(string(b), "excluded-final-output") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in output missing")
		}
		time.Sleep(time.Millisecond * 10)
	}
	old := readAgentProcesses
	t.Cleanup(func() { readAgentProcesses = old })
	b, _ := tmuxCmd("display-message", "-p", "-t", pane, "#{pane_pid}").Output()
	root := strings.TrimSpace(string(b))
	shell := parseAgentProcesses(root + " 0 1 1 Sun Nov 1 12:00:00 2026 bash\n")
	readAgentProcesses = func(string) ([]agentProcess, error) { return shell, nil }
	if err := remotePaneAccess(pane); err != nil {
		t.Fatal(err)
	}
	if data, err := remoteSnapshot(pane, "focus"); err != nil || !strings.Contains(data.(string), "excluded-final-output") {
		t.Fatal(data, err)
	}
	if _, err := captureLiveScreen(pane); err != nil {
		t.Fatal(err)
	}
	if status, _, data := remoteTerminalHistory(remote.Message{Type: "terminal_history", Pane: pane}); status != "ok" || data == nil {
		t.Fatal(status, data)
	}
	// Competing foreground agents must not inherit this shell's grant.
	readAgentProcesses = func(string) ([]agentProcess, error) {
		return parseAgentProcesses(root + " 0 1 2 Sun Nov 1 12:00:00 2026 bash\n2 " + root + " 2 2 Sun Nov 1 12:00:00 2026 claude\n3 " + root + " 2 2 Sun Nov 1 12:00:00 2026 codex\n"), nil
	}
	if err := remotePaneAccess(pane); err == nil {
		t.Fatal("ambiguous tree inherited shell grant")
	}
}

func TestPhoneReviewArgumentEvidence(t *testing.T) {
	id := "11111111-1111-1111-1111-111111111111"
	for _, args := range [][]string{{"codex", "prompt resume " + id}, {"codex", "prompt", "resume", id}, {"codex", "--config", "resume", id}, {"claude", "prompt --resume " + id}, {"claude", "--model", "--resume", id}, {"claude", "--", "--resume", id}} {
		engine := args[0]
		if got := detectedSessionID(&detectedAgent{engine: engine, process: agentProcess{argv: args}}); got != "" {
			t.Fatal(args, got)
		}
	}
	for _, engine := range []string{"claude", "codex"} {
		flag := "--resume"
		if engine == "codex" {
			flag = "resume"
		}
		a := &detectedAgent{engine: engine, process: agentProcess{argv: []string{engine, flag, id}}}
		if got := detectedSessionID(a); got != id {
			t.Fatal(got)
		}
		a.process.identityUnavailable = true
		if got := detectedSessionID(a); got != "" {
			t.Fatal("unverified argv granted access", got)
		}
	}
	args, err := readProcessArguments(os.Getpid())
	if runtime.GOOS == "linux" {
		if err != nil || len(args) == 0 {
			t.Fatal(args, err)
		}
	} else if err == nil {
		t.Fatal("unsupported platform must refuse exact argument evidence")
	}
}

func TestPhoneReviewSettingsTransaction(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			verb := "on"
			if i%2 == 0 {
				verb = "off"
			}
			if err := remoteAccess([]string{verb, "codex:chosen"}, io.Discard); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	s, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.RemoteIncluded) > 1 || len(s.RemoteExcluded) != 0 {
		t.Fatal("partial access transaction", s)
	}
	saveLauncherCache([]aiSession{{ID: "historical", Tool: "codex"}})
	chooseRemoteAccess(t, "codex:historical", "loops")
	if got := remoteContractorOwner(&contractor{Parent: "historical"}); got != "" {
		t.Fatal("bare historical parent borrowed current owner", got)
	}
}

func TestPhoneReviewSubscriptionRefusals(t *testing.T) {
	tmuxTestServer(t, "ptln-review-subscriptions")
	_, route := remoteInputFixture(t)
	pane := openTagged(t, Spec{Engine: "codex", Key: "hidden", Argv: []string{"sleep", "60"}})
	if err := updateRemoteInclusions(func([]string) []string { return nil }); err != nil {
		t.Fatal(err)
	}
	call := phoneAccessWire(t, route)
	for _, topic := range []string{"chat", pane, "unknown"} {
		results := call(remote.Message{Type: "sub", ID: "sub-" + topic, Pane: topic, Mode: "focus"})
		found := false
		for _, r := range results {
			if r.ID == "sub-"+topic {
				found = true
				if r.Status != "refused" || r.Data != nil || !strings.Contains(r.Reason, "ptln remote access") || !strings.Contains(r.Reason, "refused") {
					t.Fatal(r)
				}
			}
		}
		if !found {
			t.Fatal("missing subscription refusal", topic, results)
		}
	}
	chooseRemoteAccess(t, "chat")
	msg := remote.Message{Type: "chat_limit", ID: "retry", Data: map[string]int{"limit": 20}}
	store, _ := remoteInputFixture(t)
	if err := remoteAccess([]string{"off", "chat"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if r := store.handle(route, msg, time.Now()); r.Status != "refused" {
		t.Fatal(r)
	}
	chooseRemoteAccess(t, "chat")
	if r := store.handle(route, msg, time.Now()); r.Status != "ok" {
		t.Fatal("grant did not release retry", r)
	}
}
