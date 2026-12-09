package main

import (
	"strings"
	"testing"
)

func TestCompactSessionRows(t *testing.T) {
	st := gateStyle{tmuxTheme()}
	t.Setenv("HOME", "/Users/example")
	it := tmuxMenuItem{paneID: "%4", num: "4", label: "CODEX Website", dir: "/Users/example/dev/website"}
	for _, selected := range []bool{false, true} {
		line := stripANSI(menuRow(st, it, selected, false, 100))
		if !strings.Contains(line, "4   CODEX Website") || !strings.Contains(line, "~/dev/website") || strings.Contains(line, "idle") || len([]rune(line)) != 100 {
			t.Fatalf("%q", line)
		}
	}
	it.model, it.status, it.elapsed, it.activity = "claude-opus-4-8", "active", "2m 14s", "running tests"
	line := stripANSI(menuRow(st, it, false, false, 104))
	if !strings.Contains(line, "opus 4.8") || !strings.Contains(line, "working 2m 14s · running tests") {
		t.Fatal(line)
	}
}
func TestMenuSummary(t *testing.T) {
	cases := []struct {
		items []tmuxMenuItem
		want  string
	}{
		{[]tmuxMenuItem{{label: "new session", key: "n"}}, ""}, // no live agents → no banner
		{[]tmuxMenuItem{{status: "active"}, {status: "active"}}, "2 working"},
		{[]tmuxMenuItem{{status: "active"}, {status: "waiting"}, {status: "waiting"}, {label: "cmd"}}, "1 working · 2 needs you"},
	}
	for _, c := range cases {
		if got := menuSummary(c.items); got != c.want {
			t.Errorf("menuSummary = %q, want %q", got, c.want)
		}
	}
}

// stripANSI removes escape sequences so width assertions measure what a human sees.
func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
