package main

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

func remoteIncludeCreated(id string) error {
	if err := remoteMayInclude(id); err != nil {
		return err
	}
	return updateRemoteInclusions(func(ids []string) []string { return withID(ids, id) })
}

// A grant made for a shell ends when that shell is closed.
func remoteForgetShell(id string) {
	if remoteShellGrant(id) && id != "terminal:new" && id != "phone:new" {
		_ = updateRemoteInclusions(func(ids []string) []string { return withoutID(ids, id) })
	}
}

// Called only by shell_open after creation; session_open must never call this.
func remoteIncludeNewShell(pane string) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	id := "terminal:" + hex.EncodeToString(nonce[:])
	if err := tmuxCmd("set-option", "-p", "-t", pane, "@ptln_key", id).Run(); err != nil {
		return err
	}
	return remoteIncludeCreated(id)
}

// Assigned when the person turns a shell pane on (ptln remote access on terminal:%N), never by
// a listing. The pane option survives child exit and respawn; a new pane gets a new nonce.
func remoteLocalTerminalID(pane string) (string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	id := "terminal:local-" + hex.EncodeToString(nonce[:])
	if err := tmuxCmd("set-option", "-o", "-p", "-t", pane, "@ptln_terminal_id", id).Run(); err != nil {
		return "", err
	}
	out, err := tmuxCmd("show-options", "-p", "-v", "-t", pane, "@ptln_terminal_id").Output()
	return strings.TrimSpace(string(out)), err
}
