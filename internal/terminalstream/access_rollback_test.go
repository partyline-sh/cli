package terminalstream

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"partyline.sh/partyline/internal/phoneterm"
	"partyline.sh/partyline/internal/remote"
)

func TestCreatedGrantFailureRollsBackTerminal(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SHELL", "/bin/sh")
	r := phoneterm.Registry{Root: t.TempDir(), Socket: fmt.Sprintf("ptln-test-grant-rollback-%d", os.Getpid())}
	defer exec.Command("tmux", "-L", r.Socket, "kill-server").Run()
	fail := true
	m := New(r, func(owner, id, action string) error {
		if action == "created" && fail {
			return errors.New("grant write failed")
		}
		return nil
	})
	defer m.Close()
	msg := remote.Message{Type: "term_open", ID: "retry", Data: map[string]int{"columns": 80, "rows": 24}}
	if err := m.Submit("phone", msg); err != nil {
		t.Fatal(err)
	}
	if got := next(t, m, "term_result"); got.Status != "refused" {
		t.Fatal(got)
	}
	if rows, err := r.List("phone"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	fail = false
	if err := m.Submit("phone", msg); err != nil {
		t.Fatal(err)
	}
	if got := next(t, m, "term_result"); got.Status != "ok" {
		t.Fatal(got)
	}
}
