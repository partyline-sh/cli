//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/creack/pty"
)

type chatClipboardPTYModel struct {
	chatPopup
	ready string
}

func (m chatClipboardPTYModel) Init() tea.Cmd {
	return tea.Batch(m.chatPopup.Init(), func() tea.Msg {
		_, room, _, _, _, _ := m.layout(gateStyle{tmuxTheme()})
		// Coordinates are one-based on the wire. Select the complete fixture line.
		drag := fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<32;%d;%dM\x1b[<0;%d;%dm", m.margin()+1, room, m.margin()+12, room, m.margin()+12, room)
		data, _ := json.Marshal(drag)
		_ = os.WriteFile(m.ready, data, 0o600)
		return nil
	})
}

func runChatClipboardPTYFixture(root string, remote bool) {
	chatClipboardIsLocal = func() bool { return !remote }
	if remote {
		// A headless SSH host has no native clipboard. Exercise the real OSC 52
		// command from Bubble Tea and the real connect PTY bridge on the client.
		_ = os.Setenv("TMUX", "")
		_ = os.Setenv("SSH_CONNECTION", "fixture")
		chatClipboardWrite = func(string) (bool, error) { return false, nil }
	}
	m := newChatPopup(true)
	m.w, m.h, m.lines = 100, 30, []string{"copy fixture"}
	_, _ = tea.NewProgram(chatClipboardPTYModel{chatPopup: m, ready: filepath.Join(root, "copy-ready")}).Run()
}

func TestChatClipboardPTYFixture(t *testing.T) {
	if os.Getenv("PARTYLINE_CHAT_CLIPBOARD_PTY") != "1" {
		return
	}
	runChatClipboardPTYFixture(os.Getenv("PARTYLINE_DESKTOP_CONNECT_ROOT"), false)
	os.Exit(0)
}

// Both cases run the actual chat renderer/input loop. The remote case also runs
// connect's real SSH PTY/input/output loop. Only SSH transport and pbcopy are fake;
// the person's clipboard and running Partyline tmux server are never touched.
func TestChatClipboardPTYLocalAndConnect(t *testing.T) {
	for _, mode := range []string{"local", "connect"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "bin")
			if err := os.MkdirAll(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(root, "home"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "pbcopy"), []byte("#!/bin/sh\ncat > \"$PARTYLINE_CLIPBOARD_CAPTURE\"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			fixture := "TestChatClipboardPTYFixture"
			tmux := ""
			if mode == "local" {
				const socket = "ptln-test-chat-copy-pty"
				tmuxTestServer(t, socket)
				openTagged(t, Spec{Key: "copy-fixture", Label: "copy fixture", Argv: []string{"sleep", "300"}})
				tmux = "/tmp/" + socket + ",1,0"
			} else {
				fixture = "TestDesktopConnectFixture"
				script := "#!/bin/sh\nexec " + shQuote(exe) + " -test.run=^TestDesktopConnectFixture$ -- \"$@\"\n"
				if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(exe, "-test.run=^"+fixture+"$")
			cmd.Env = append(os.Environ(), "PARTYLINE_CHAT_CLIPBOARD_PTY=1", "PARTYLINE_DESKTOP_CONNECT_FIXTURE=1", "PARTYLINE_DESKTOP_CONNECT_ROOT="+root, "PARTYLINE_CLIPBOARD_CAPTURE="+filepath.Join(root, "clipboard"), "HOME="+filepath.Join(root, "home"), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TMUX="+tmux, "SSH_CONNECTION=", "SSH_CLIENT=", "SSH_TTY=", "TERM=xterm-256color")
			terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: 100})
			if err != nil {
				t.Fatal(err)
			}
			defer terminal.Close()
			defer cmd.Process.Kill()
			readDone := make(chan struct{})
			tracePath := filepath.Join(root, "terminal-output")
			trace, err := os.Create(tracePath)
			if err != nil {
				t.Fatal(err)
			}
			defer trace.Close()
			go func() { _, _ = io.Copy(trace, terminal); close(readDone) }()
			waitFile := func(name string, ready func([]byte) bool) []byte {
				t.Helper()
				deadline := time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					data, err := os.ReadFile(filepath.Join(root, name))
					if err == nil && ready(data) {
						return data
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatalf("%s: timed out waiting for %s", mode, name)
				return nil
			}
			data := waitFile("copy-ready", func(b []byte) bool { return len(b) > 0 })
			var drag string
			if err := json.Unmarshal(data, &drag); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(terminal, drag); err != nil {
				t.Fatal(err)
			}
			copied := waitFile("clipboard", func(b []byte) bool { return len(b) > 0 })
			if string(copied) != "copy fixture" {
				t.Fatalf("%s: clipboard bytes differ: %q", mode, copied)
			}
			_, _ = io.WriteString(terminal, "\x03")
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			select {
			case err := <-exited:
				if err != nil && !strings.Contains(err.Error(), "signal") {
					_ = terminal.Close()
					<-readDone
					data, _ := os.ReadFile(tracePath)
					t.Fatalf("%v: %s", err, data)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("chat fixture did not exit")
			}
			_ = terminal.Close()
			<-readDone
		})
	}
}
