#!/bin/bash
# Run outside Codex's outer sandbox. Keep denial logs private: they can name
# unrelated processes and paths. Never echo model output or authentication.
set -euo pipefail
if [[ $(uname -s) != Darwin ]]; then
  echo 'Requires macOS sandbox-exec.' >&2
  exit 1
fi
/usr/bin/sandbox-exec -p '(version 1)(allow default)' /usr/bin/true
umask 077
evidence_dir=$(mktemp -d "${TMPDIR:-/tmp}/ptln-isolation.XXXXXX")
/usr/bin/log stream --style compact --predicate 'subsystem == "com.apple.sandbox.reporting" OR (eventMessage CONTAINS[c] "Sandbox:" AND eventMessage CONTAINS[c] "deny")' >"$evidence_dir/denials.log" 2>&1 &
log_pid=$!
trap 'kill "$log_pid" 2>/dev/null || true; wait "$log_pid" 2>/dev/null || true' EXIT
sleep 1
if ! kill -0 "$log_pid" 2>/dev/null; then
  echo "Denial logging failed; inspect $evidence_dir/denials.log" >&2
  exit 1
fi
printf 'Private sandbox denial log: %s/denials.log\n' "$evidence_dir"
PTLN_REAL_CODEX=1 go test . -run '^TestJobsEngineIsolation' -count=1 -v
