package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Auth copies are untrusted. Never include their contents or parse errors in logs.
func jobsPrepareCodexHome(authHome, dir string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, err
	}
	auth, err := os.ReadFile(filepath.Join(authHome, "auth.json"))
	if err != nil {
		return nil, errors.New("cannot read Codex authentication; run codex login with your CODEX_HOME before starting the job")
	}
	if auth != nil {
		if err := os.WriteFile(filepath.Join(dir, "auth.json"), auth, 0600); err != nil {
			return nil, err
		}
	}
	// Ignore user config at launch; keep a minimal config for subprocesses too.
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("cli_auth_credentials_store = \"file\"\n"), 0600); err != nil {
		_ = os.Remove(filepath.Join(dir, "auth.json"))
		return nil, err
	}
	return auth, nil
}

const jobsCodexLoginChangedNote = "Codex changed its login during the run; the main codex login may need repeating"

// The run copy is agent-writable and cannot authenticate a refresh. Compare
// bytes only, delete it, and leave the person's authentication untouched.
func jobsFinishCodexHome(root *os.Root, original []byte, log io.Writer) bool {
	// Hold the root opened before the engine starts so symlink replacement
	// cannot redirect inspection or cleanup outside this private directory.
	defer func() {
		_ = root.Chmod(".", 0700)
		if err := root.RemoveAll("auth.json"); err != nil {
			fmt.Fprintln(log, "Codex auth: copy removal failed")
		}
	}()
	f, err := root.OpenFile("auth.json", os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if os.IsNotExist(err) && original == nil {
		return false
	}
	changed := true
	if err == nil {
		info, statErr := f.Stat()
		if statErr == nil && info.Mode().IsRegular() {
			candidate, readErr := io.ReadAll(io.LimitReader(f, int64(len(original))+1))
			changed = original == nil || readErr != nil || !bytes.Equal(original, candidate)
		}
		f.Close()
	}
	if changed {
		fmt.Fprintln(log, jobsCodexLoginChangedNote)
	} else {
		fmt.Fprintln(log, "Codex auth: unchanged")
	}
	return changed
}
