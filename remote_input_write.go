package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os/exec"
	"strings"
	"time"

	"partyline.sh/partyline/internal/remote"
)

// remoteGuardedWrite decides access again and writes to the pane while holding the settings lock
// that `ptln remote access off` needs to commit. A request is checked when it arrives, but its
// keys, and the Enter that follows a pasted message, are written later; without this an Enter
// could be typed into a session after its access was turned off.
//
// The lock must not be held behind a tmux that has stopped answering, or turning access off
// would wait with it: each write is one tmux command with a short deadline (tmuxWrite).
func remoteGuardedWrite(pane string, write func() error) error {
	return withSettingsLock(func() error {
		if err := remotePaneAccess(pane); err != nil {
			return err
		}
		return write()
	})
}

func runRemoteInput(m remote.Message) error {
	identity, err := bindRemoteInput(m)
	if err != nil {
		return err
	}
	data := m.Data.(string)
	if m.Kind == "key" {
		return remoteGuardedWrite(m.Pane, func() error { return tmuxWrite(nil, "send-keys", "-t", m.Pane, "--", data) })
	}
	if err := insertRemoteInput(m); err != nil {
		return err
	}
	if m.Kind == "text" {
		// Agent composers suppress Enter while processing a paste burst.
		time.Sleep(300 * time.Millisecond)
		current, err := remotePaneIdentity(m.Pane)
		if err != nil || current != identity {
			return errors.New("agent changed or exited; no Enter sent")
		}
		return remoteGuardedWrite(m.Pane, func() error { return tmuxWrite(nil, "send-keys", "-t", m.Pane, "--", "Enter") })
	}
	return nil
}

func insertRemoteInput(m remote.Message) error {
	return remoteGuardedWrite(m.Pane, func() error { return insertRemoteInputUnchecked(m) })
}

func insertRemoteInputUnchecked(m remote.Message) error {
	data := m.Data.(string)
	if m.Kind == "paste" || strings.Contains(data, "\n") {
		// Unique buffer names avoid interfering with the person's clipboard.
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		name := "ptln-remote-" + hex.EncodeToString(nonce[:])
		if err := tmuxWrite(strings.NewReader(data), "load-buffer", "-b", name, "--", "-"); err != nil {
			return err
		}
		defer func() { _ = tmuxWrite(nil, "delete-buffer", "-b", name) }()
		if err := tmuxWrite(nil, "paste-buffer", "-p", "-d", "-b", name, "-t", m.Pane); err != nil {
			return err
		}
	} else if err := tmuxWrite(nil, "send-keys", "-t", m.Pane, "-l", "--", remoteTmuxLiteral(data)); err != nil {
		return err
	}
	return nil
}

// tmux's argv parser treats a trailing semicolon as a command separator even
// after --. Escape that separator for tmux (there is no shell to escape for).
func remoteTmuxLiteral(data string) string {
	if strings.HasSuffix(data, ";") {
		return data[:len(data)-1] + "\\;"
	}
	return data
}

// remoteWriteTimeout bounds one tmux command that writes to a pane.
var remoteWriteTimeout = 3 * time.Second

// tmuxWrite runs one tmux command and gives up, killing it, after remoteWriteTimeout.
func tmuxWrite(stdin io.Reader, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), remoteWriteTimeout)
	defer cancel()
	base := tmuxCmd(args...)
	cmd := exec.CommandContext(ctx, base.Path, base.Args[1:]...)
	cmd.Env, cmd.Stdin = base.Env, stdin
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("tmux did not answer in time")
		}
		return err
	}
	return nil
}
