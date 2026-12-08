package terminalstream

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"partyline.sh/partyline/internal/phoneterm"
	"partyline.sh/partyline/internal/remote"
)

// Access is asked again where input is written to the terminal, and for an idle attachment when
// the host asks: a refusal ends the attachment, says why once, and nothing is typed.
func TestAccessIsDecidedAtTheTerminalWrite(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SHELL", "/bin/bash")
	r := phoneterm.Registry{Root: t.TempDir(), Socket: fmt.Sprintf("ptln-test-access-%d", os.Getpid())}
	defer exec.Command("tmux", "-L", r.Socket, "kill-server").Run()
	m := New(r, nil)
	defer m.Close()
	var off atomic.Bool
	m.Access = func(owner, id string) error {
		if off.Load() {
			return errors.New("terminal refused: rule")
		}
		return nil
	}
	open := func() (session, epoch string) {
		if err := m.Submit("phone", remote.Message{Type: "term_open", ID: "request", Data: map[string]int{"columns": 80, "rows": 24}}); err != nil {
			t.Fatal(err)
		}
		opened := next(t, m, "term_result")
		if opened.Status != "ok" {
			t.Fatal(opened)
		}
		return opened.Pane, opened.Data.(map[string]any)["attachment"].(string)
	}
	typed := func(session string) string {
		out, _ := exec.Command("tmux", "-L", r.Socket, "capture-pane", "-p", "-t", phoneterm.Prefix+session).CombinedOutput()
		return string(out)
	}
	input := func(session, epoch string, seq uint64, text string) {
		if err := m.Submit("phone", remote.Message{Type: "term_input", ID: epoch, Pane: session, Revision: seq, Data: base64.StdEncoding.EncodeToString([]byte(text))}); err != nil {
			t.Fatal(err)
		}
	}
	session, epoch := open()
	input(session, epoch, 1, "echo ALLOWED-$((40+2))\r")
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(typed(session), "ALLOWED-42"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("allowed input was not typed")
		}
	}
	off.Store(true)
	input(session, epoch, 2, "echo REFUSED-$((40+2))\r")
	if exit := next(t, m, "term_exit"); exit.Pane != session || exit.ID != epoch || exit.Reason != "terminal refused: rule" {
		t.Fatal(exit)
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(typed(session), "REFUSED") {
		t.Fatal("input was typed after access was refused")
	}

	// An idle attachment: nothing is typed or printed, and it is ended all the same.
	off.Store(false)
	idle, idleEpoch := open()
	off.Store(true)
	m.Recheck()
	if exit := next(t, m, "term_exit"); exit.Pane != idle || exit.ID != idleEpoch || exit.Reason != "terminal refused: rule" {
		t.Fatal(exit)
	}
	m.Recheck() // already ended: not told twice
	select {
	case event := <-m.Events:
		if event.Message.Type == "term_exit" && event.Message.Pane == idle && event.Message.Reason == "terminal refused: rule" {
			t.Fatal("told twice", event.Message)
		}
	case <-time.After(300 * time.Millisecond):
	}
}
