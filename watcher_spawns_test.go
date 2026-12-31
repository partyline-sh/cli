package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// spawnCounter puts tmux and ps on PATH as wrappers that count every run, then run the real one.
func spawnCounter(t *testing.T) (count func() int, reset func()) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "spawns.log")
	for _, name := range []string{"tmux", "ps"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Skip(name + " not installed")
		}
		script := fmt.Sprintf("#!/bin/sh\necho %s >> %q\nexec %q \"$@\"\n", name, log, real)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	count = func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "\n")
	}
	reset = func() { _ = os.Remove(log) }
	return count, reset
}

// spawnTestPanes opens n claude panes, each a shell script named claude printing its own line.
func spawnTestPanes(t *testing.T, n int) []string {
	t.Helper()
	bin := t.TempDir()
	claude := filepath.Join(bin, "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\necho \"screen of $1\"\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var panes []string
	for i := 0; i < n; i++ {
		args := []string{"new-window", "-d", "-P", "-F", "#{pane_id}", "-t", tmuxSessionName}
		if i == 0 {
			args = []string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-s", tmuxSessionName, "-x", "120", "-y", "40"}
		}
		out, err := tmuxCmd(append(args, claude, fmt.Sprint("p", i))...).Output()
		if err != nil {
			t.Fatal(err)
		}
		pane := strings.TrimSpace(string(out))
		spec, _ := json.Marshal(Spec{Label: "claude", Key: fmt.Sprintf("00000000-0000-4000-8000-%012d", i), Argv: []string{"claude"}, Engine: "claude"})
		if err := tmuxCmd("set-option", "-p", "-t", pane, "@ptln_spec", base64.StdEncoding.EncodeToString(spec)).Run(); err != nil {
			t.Fatal(err)
		}
		panes = append(panes, pane)
	}
	for _, p := range panes { // wait for each script to print
		for i := 0; i < 200; i++ {
			if out, _ := tmuxCmd("capture-pane", "-p", "-t", p).Output(); strings.Contains(string(out), "screen of") {
				break
			}
			tmuxCmd("list-sessions").Run()
		}
	}
	return panes
}

// Every pane's screen is read by one tmux process, each screen under its own pane.
func TestCaptureScreensIsOneProcess(t *testing.T) {
	tmuxTestServer(t, "ptln-capture-batch-test")
	panes := spawnTestPanes(t, 3)
	count, reset := spawnCounter(t)
	reset()
	screens := tmuxCaptureScreens(panes)
	if n := count(); n != 1 {
		t.Fatalf("%d processes for 3 screens, want 1", n)
	}
	for i, p := range panes {
		if !strings.Contains(screens[p], fmt.Sprintf("screen of p%d\n", i)) {
			t.Fatalf("pane %s's screen: %q", p, screens[p])
		}
	}
	if got := tmuxCaptureScreens(append([]string{"%999"}, panes...)); len(got) != 3 {
		t.Fatalf("with a pane gone, the others are still read: %d screens", len(got))
	}
}

// What the watcher runs on each tick and for each look at the state's inputs, and working the
// state out, start as many processes with two panes as with eight: no process per pane.
func TestWatcherSpawnsDoNotGrowWithPanes(t *testing.T) {
	prev := tmuxServerUp
	t.Cleanup(func() { tmuxServerUp = prev })
	tmuxServerUp = realTmuxServerUp // the state is worked out from the server
	spawns := func(n int) (probe, inputs, state int) {
		tmuxTestServer(t, fmt.Sprintf("ptln-spawns-test-%d", n))
		spawnTestPanes(t, n)
		count, reset := spawnCounter(t)
		reset()
		if len(chatPanes()) != n {
			t.Fatalf("chatPanes did not find the %d claude panes", n)
		}
		probe = count()
		reset()
		stateInputs(nil)
		inputs = count()
		reset()
		currentMachineStateWatched()
		state = count()
		return
	}
	p2, i2, s2 := spawns(2)
	p8, i8, s8 := spawns(8)
	t.Logf("processes with 2 and 8 panes: probe %d, %d; inputs %d, %d; state %d, %d", p2, p8, i2, i8, s2, s8)
	if p2 != p8 || i2 != i8 || s2 != s8 {
		t.Fatalf("processes grew with panes: probe %d→%d, inputs %d→%d, state %d→%d", p2, p8, i2, i8, s2, s8)
	}
	if p8 > 2 || i8 > 2 || s8 > 8 {
		t.Fatalf("too many processes: probe %d, inputs %d, state %d", p8, i8, s8)
	}
}
