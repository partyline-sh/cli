package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// A systemd-launched or long-lived tmux server does not inherit the attaching
// client's SSH environment. Inspect the client that tmux will deliver to instead.
// Unknown/headless origins retain terminal clipboard delivery, without writing
// to a desktop on the server.
var chatClipboardIsLocal = func() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	data, err := tmuxCmd("display-message", "-p", "#{client_pid}").Output()
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return false
	}
	return chatClipboardClientLocal(pid, func(pid int) (int, string, error) {
		// comm is the executable name, never the process arguments or environment.
		data, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "ppid=", "-o", "comm=").Output()
		fields := strings.SplitN(strings.TrimSpace(string(data)), " ", 2)
		if err != nil || len(fields) != 2 {
			return 0, "", err
		}
		parent, err := strconv.Atoi(fields[0])
		return parent, strings.TrimSpace(fields[1]), err
	})
}

func chatClipboardClientLocal(pid int, parent func(int) (int, string, error)) bool {
	seen := make(map[int]bool)
	for depth := 0; pid > 1 && depth < 64 && !seen[pid]; depth++ {
		seen[pid] = true
		next, executable, err := parent(pid)
		if err != nil {
			return false
		}
		name := filepath.Base(executable)
		if strings.HasPrefix(name, "sshd") || name == "mosh-server" {
			return false
		}
		switch name {
		case "iTerm2", "Terminal", "ghostty", "alacritty", "wezterm-gui", "kitty", "Warp", "Hyper", "Rio", "Tabby", "Code", "Cursor", "Windsurf", "Zed", "Codex":
			return true
		}
		pid = next
	}
	return false
}
