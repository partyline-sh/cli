package main

import (
	"errors"
	"testing"
)

func TestChatClipboardUsesAttachingClientOrigin(t *testing.T) {
	type process struct {
		parent     int
		executable string
	}
	for _, tc := range []struct {
		name      string
		processes map[int]process
		local     bool
	}{
		{"local iTerm", map[int]process{10: {11, "tmux"}, 11: {12, "ptln"}, 12: {13, "-zsh"}, 13: {14, "/usr/bin/login"}, 14: {15, "/Users/test/iTermServer-3.7.0"}, 15: {1, "/Applications/iTerm.app/Contents/MacOS/iTerm2"}}, true},
		{"local Terminal", map[int]process{10: {11, "tmux"}, 11: {12, "zsh"}, 12: {1, "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal"}}, true},
		{"SSH client despite local server", map[int]process{10: {11, "tmux"}, 11: {12, "-zsh"}, 12: {1, "sshd-session"}}, false},
		{"headless", map[int]process{10: {11, "tmux"}, 11: {1, "launchd"}}, false},
		{"ancestry loop", map[int]process{10: {11, "tmux"}, 11: {10, "zsh"}}, false},
		{"unavailable process", map[int]process{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := chatClipboardClientLocal(10, func(pid int) (int, string, error) {
				p, ok := tc.processes[pid]
				if !ok {
					return 0, "", errors.New("process unavailable")
				}
				return p.parent, p.executable, nil
			})
			if got != tc.local {
				t.Fatalf("local=%v, want %v", got, tc.local)
			}
		})
	}
}
