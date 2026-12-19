package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Keep tmux's buffer and SSH clipboard delivery, but use the native writer for
// an attached local Mac terminal instead of depending on OSC 52 permission.
func chatCopyText(text string) tea.Cmd {
	lines := strings.Count(text, "\n") + 1
	if insidePtlnTmux() {
		return func() tea.Msg {
			var native bool
			var nativeErr error
			if chatClipboardIsLocal() {
				native, nativeErr = chatClipboardWrite(text)
			}
			cmd := tmuxCmd("load-buffer", "-w", "-")
			cmd.Stdin = strings.NewReader(text)
			if err := cmd.Run(); err != nil {
				return chatCopied{lines: lines, native: native, err: errors.Join(nativeErr, fmt.Errorf("tmux copy: %w", err))}
			}
			markCopied()
			return chatCopied{lines: lines, native: native, tmux: true, err: nativeErr}
		}
	}
	return tea.Batch(tea.SetClipboard(text), func() tea.Msg {
		ok, err := chatClipboardWrite(text)
		return chatCopied{lines: lines, native: ok, err: err}
	})
}

var chatClipboardWrite = func(text string) (bool, error) {
	writer := clipboardCmd()
	if writer == "" {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", writer)
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("%s: %w", strings.Fields(writer)[0], err)
	}
	return true, nil
}
