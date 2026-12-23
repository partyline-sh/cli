// Shared CLI helpers used across the shell + account/team commands.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"partyline.sh/partyline/internal/api"
	"partyline.sh/partyline/internal/brand"
)

// stateDir is MACHINE-local state: tray preference, version-check cache, workspace layout,
// telemetry install-id, the ssh host key. None of it belongs to a control plane, so it stays at
// ~/.partyline regardless of which one PARTYLINE_API points at — otherwise switching environment
// would silently re-onboard you and mint a new telemetry identity.
func stateDir() string {
	home, _ := os.UserHomeDir()
	d := filepath.Join(home, ".partyline")
	_ = os.MkdirAll(d, 0o700)
	return d
}

// daemonDir is CONTROL-PLANE state: the device token, job records, worklists, injected globals,
// consult budget. A daemon is registered to exactly one control plane, so this lives under the
// per-environment root (api.ConfigDir) — production keeps ~/.partyline/daemon, staging gets its
// own. Without the split, running a staging daemon on a machine would overwrite the prod daemon's
// identity and the fleet would quietly lose a node.
func daemonDir() string {
	d := filepath.Join(api.ConfigDir(), "daemon")
	_ = os.MkdirAll(d, 0o700)
	return d
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ptln:", err)
	os.Exit(1)
}

// pokeStatus nudges tmux to repaint the status line after something changed underneath it. A no-op
// when this machine has no partyline tmux config, which is the common case outside a session.
func pokeStatus() {
	if _, err := os.Stat(filepath.Join(stateDir(), "tmux.conf")); err != nil {
		return
	}
	_ = tmuxCmd("refresh-client", "-S").Run()
}

// selfExe is this binary's absolute path, used wherever partyline writes a command line that will
// be run later — hook configs above all. os.Args[0] is the fallback and is only reached when the
// executable cannot be resolved at all.
func selfExe() string {
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return os.Args[0]
}

// expandTilde resolves a leading ~ in a user-supplied path.
func expandTilde(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p[1:], "/"))
		}
	}
	return p
}

// openBrowser opens a URL in the user's default browser, best-effort and never blocking.
// Never from a test: a test runs on someone's machine, and a page opening there takes their screen.
func openBrowser(url string) {
	if testing.Testing() {
		return
	}
	switch runtime.GOOS {
	case "darwin":
		_ = hostCommand("open", url).Start()
	case "linux":
		_ = hostCommand("xdg-open", url).Start()
	}
}

// plural picks the singular or plural wording for a count.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// clipVis truncates to a VISIBLE width, counting what a terminal renders rather than bytes, so a
// string carrying ANSI colour or wide runes is not cut mid-escape.
func clipVis(s string, w int) string {
	if w <= 0 {
		return ""
	}
	return brand.ClipEllipsis(s, w)
}

// oneLine flattens whitespace so a multi-line body renders on one row.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// firstLineOf returns everything before the first newline.
func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// shellQuote quotes a string for safe inclusion in a shell command line.
func shellQuote(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\"'$`\\") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}
