package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The files that hold a restricted claude session's MCP servers. Each is the person's own
// definitions, which can carry tokens, so: written 0600 in a folder of Partyline's own (0700),
// never put on a command line, never logged, and kept from every session outside a boundary by
// the read block (protectedPaths), since a file for a session inside one holds servers that
// boundary claims. claude is exec'd into its pane, so nothing is left to remove the file when the
// session ends: the watcher (mcpConfigSweeper) and every new write remove each file no running
// process names, once it is past its grace.

func mcpConfigDir() string { return filepath.Join(stateDir(), "mcp-configs") }

// mcpConfigOurs: path is a file in that folder.
func mcpConfigOurs(path string) bool {
	return filepath.IsAbs(path) && filepath.Dir(filepath.Clean(path)) == mcpConfigDir()
}

// writeMCPConfig writes servers as claude's --mcp-config file and returns its path.
func writeMCPConfig(servers map[string]json.RawMessage) (string, error) {
	data, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(mcpConfigDir(), 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(mcpConfigDir(), 0o700); err != nil {
		return "", err
	}
	sweepMCPConfigs(time.Now()) // so files of ended sessions do not pile up where no watcher runs
	id := make([]byte, 12)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	path := filepath.Join(mcpConfigDir(), "claude-"+hex.EncodeToString(id)+".json")
	return path, relayPrivateFile(path, data) // created 0600 (os.CreateTemp), then renamed
}

// mcpConfigGrace is how long a new file is kept before it must be named by a running process:
// the time between writing it and its claude starting.
const mcpConfigGrace = 2 * time.Minute

// processArgs is the command line of every running process, one per line. A variable so a
// test can stand in for ps.
var processArgs = func() (string, error) {
	out, err := exec.Command("ps", "-A", "-ww", "-o", "args=").Output()
	return string(out), err
}

// sweepMCPConfigs removes each file no running process names, once it is older than the grace.
// When the processes cannot be listed nothing is removed.
func sweepMCPConfigs(now time.Time) {
	entries, err := os.ReadDir(mcpConfigDir())
	if err != nil || len(entries) == 0 {
		return
	}
	running, err := processArgs()
	if err != nil {
		return
	}
	for _, e := range entries {
		path := filepath.Join(mcpConfigDir(), e.Name())
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < mcpConfigGrace || strings.Contains(running, path) {
			continue
		}
		_ = os.Remove(path)
	}
}

// mcpConfigSweeper is the watcher's part: a sweep at most once a minute.
func mcpConfigSweeper() func() {
	var last time.Time
	return func() {
		if time.Since(last) < time.Minute {
			return
		}
		last = time.Now()
		sweepMCPConfigs(last)
	}
}
