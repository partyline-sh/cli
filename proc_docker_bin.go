package main

import (
	"os"
	"path/filepath"
)

// The wrapper scripts in ~/.partyline/bin, written by the watcher and rewritten when this binary
// moves. Each hands its arguments to `ptln _docker-wrap`; when that binary is gone (an update moved
// it before the watcher rewrote the script) it runs the next docker on PATH itself, untouched, so a
// session's docker never breaks on Partyline's account.

func dockerWrapperScript(tool, exe string) string {
	return `#!/bin/sh
# Partyline's ` + tool + ` wrapper (proc_docker_wrap.go): labels what a session starts, then runs
# the next ` + tool + ` on PATH with the same arguments.
p=` + shellQuote(exe) + `
if [ -x "$p" ]; then exec "$p" _docker-wrap ` + tool + ` "$@"; fi
self=$(cd "$(dirname "$0")" && pwd)
IFS=:
for d in $PATH; do
  [ "$d" = "$self" ] && continue
  [ -x "$d/` + tool + `" ] && [ ! -d "$d/` + tool + `" ] && exec "$d/` + tool + `" "$@"
done
echo "` + tool + `: command not found" >&2
exit 127
`
}

// procEnsureWrappers writes the docker and docker-compose wrappers when they differ from what
// this binary would write.
func procEnsureWrappers() error {
	dir := procBinDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	exe := selfExe()
	for _, tool := range []string{"docker", "docker-compose"} {
		path, want := filepath.Join(dir, tool), dockerWrapperScript(tool, exe)
		if got, err := os.ReadFile(path); err == nil && string(got) == want {
			continue
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte(want), 0o700); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	return nil
}
