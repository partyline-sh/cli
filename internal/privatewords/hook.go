package privatewords

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// HookMarker identifies a hook partyline wrote.
const HookMarker = "# ptln private-words hook"

// ChainedSuffix is appended to a hook that was already there; partyline's hook runs it first.
const ChainedSuffix = ".ptln-chained"

// HookNames are the hooks installed: the staged change, and the commit message.
var HookNames = []string{"pre-commit", "commit-msg"}

// HookScript is the hook for name. It blocks only on a finding (exit 1). Anything else that stops
// the check from running (no ptln, a ptln without this command, no list yet) prints one line and
// lets the commit through: a hook must not make a fresh clone unusable, and CI is the backstop.
func HookScript(name, bin string) string {
	check := `"$bin" private-words check --staged --hook`
	if name == "commit-msg" {
		check = `"$bin" private-words check --text "$1" --hook`
	}
	return fmt.Sprintf(`#!/bin/sh
%s (%s). Remove with: ptln private-words hook uninstall
hooks=$(dirname "$0")
if [ -x "$hooks/%s%s" ]; then "$hooks/%s%s" "$@" || exit $?; fi
bin=${PTLN_BIN:-%s}
if ! command -v "$bin" >/dev/null 2>&1; then
  echo "private-words: $bin not found, so this commit was not checked" >&2
  exit 0
fi
%s
rc=$?
case $rc in
  0) exit 0 ;;
  1) exit 1 ;;
  *) echo "private-words: the check did not run (exit $rc), so this commit was not checked" >&2; exit 0 ;;
esac
`, HookMarker, name, name, ChainedSuffix, name, ChainedSuffix, shQuote(bin), check)
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// InstallHooks writes the hooks into dir. A hook already there that partyline did not write is
// kept, renamed with ChainedSuffix, and run first. Running it again updates partyline's hooks.
func InstallHooks(dir, bin string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var notes []string
	for _, name := range HookNames {
		p := filepath.Join(dir, name)
		if b, err := os.ReadFile(p); err == nil && !strings.Contains(string(b), HookMarker) {
			if _, err := os.Stat(p + ChainedSuffix); err == nil {
				return notes, fmt.Errorf("%s exists and so does %s; move one of them first", p, p+ChainedSuffix)
			}
			if err := os.Rename(p, p+ChainedSuffix); err != nil {
				return notes, err
			}
			notes = append(notes, fmt.Sprintf("kept your %s hook as %s; it runs first", name, name+ChainedSuffix))
		}
		if err := os.WriteFile(p, []byte(HookScript(name, bin)), 0o755); err != nil {
			return notes, err
		}
		if err := os.Chmod(p, 0o755); err != nil {
			return notes, err
		}
	}
	return notes, nil
}

// UninstallHooks removes partyline's hooks and puts back the ones they chained.
func UninstallHooks(dir string) ([]string, error) {
	var notes []string
	for _, name := range HookNames {
		p := filepath.Join(dir, name)
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), HookMarker) {
			continue
		}
		if err := os.Remove(p); err != nil {
			return notes, err
		}
		notes = append(notes, "removed "+name)
		if _, err := os.Stat(p + ChainedSuffix); err == nil {
			if err := os.Rename(p+ChainedSuffix, p); err != nil {
				return notes, err
			}
			notes = append(notes, "restored your "+name+" hook")
		}
	}
	return notes, nil
}
