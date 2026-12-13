package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The person's own codex configuration and the read block.
//
// The block is a permissions profile given on the command line (codex_readblock.go). It was
// measured with a config that sets sandbox_mode to workspace-write or read-only: the deny rule
// held. It was NOT measured with sandbox_mode "danger-full-access" in the config, nor with a
// config that has its own default_permissions or [permissions.*] tables, which could carry the
// same profile name or change what the default means. So while a boundary exists a codex
// started outside it is refused when its config.toml has any of those. Nothing is written into
// the file; the person changes it, or removes the boundary.
//
// The profile names are partyline's own (partyline_boundary_rw, partyline_boundary_ro), chosen
// not to meet a name a person would pick.

var (
	codexFullAccess  = regexp.MustCompile(`(?m)^\s*sandbox_mode\s*=\s*["']danger-full-access["']`)
	codexPermissions = regexp.MustCompile(`(?m)^\s*(default_permissions\s*=|permissions\s*[.=]|\[\s*permissions\s*[.\]])`)
)

// codexConfigDefeat is why the codex configuration in home (an account's home; "" is the
// person's own, $CODEX_HOME or ~/.codex) stops a blocked codex from being started, or "". A
// file that is not there says nothing; one that cannot be read refuses.
func codexConfigDefeat(home string) string {
	if home == "" {
		home = configHome("codex")
	}
	path := filepath.Join(home, "config.toml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		return fmt.Sprintf("%s cannot be read (%v), so whether it switches codex's sandbox off is unknown", path, err)
	}
	text := string(data)
	switch {
	case codexFullAccess.MatchString(text):
		return path + ` sets sandbox_mode = "danger-full-access", which was not measured with the permission profile that keeps a boundary's files from codex (with the sandbox off the profile's deny rule is not expected to hold)`
	case codexPermissions.MatchString(text):
		line := strings.TrimSpace(codexPermissions.FindString(text))
		return path + " has permissions of its own (" + line + "…), which were not measured beside the permission profile that keeps a boundary's files from codex and could replace it"
	}
	return ""
}
