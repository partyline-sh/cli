#!/bin/bash
# GoReleaser adds a Go-only linker argument to custom compiler commands.
set -eu
args=()
for arg in "$@"; do
  case "$arg" in
    -ldflags=) ;;
    *) args+=("$arg") ;;
  esac
done
exec xcrun "${args[@]}"
