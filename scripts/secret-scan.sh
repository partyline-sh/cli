#!/usr/bin/env bash
# Q.2 — what would become public the moment this repo does.
#
# THE ORDERING THIS SERVES. Flipping a repository public is irreversible in the only sense that
# matters: clones, forks and archive crawlers see it within minutes, so making it private again
# restores nothing. The sequence is therefore fixed — SCAN, ROTATE what the scan finds, then FLIP. A
# secret found after the flip is already spent.
#
# Git HISTORY is the surface, not the working tree. A key deleted in a later commit is still in the
# pack and still served by the API, so scanning HEAD alone answers the wrong question.
#
# IT NEVER PRINTS A SECRET. Every finding is a location and a CLASS. A report that quotes the value
# is a second copy of the leak, living in a file people paste into chat.
#
# AND IT PROVES ITSELF. `selftest` runs every pattern against a synthetic sample and fails if any
# class matches nothing. That mode is not decoration: the first version of this script silently
# detected 4 of 9 classes, because `\b` is not portable in the ERE git grep uses and because a
# pattern starting with `-` was eaten as an option. Both bugs make a repo full of secrets report
# CLEAN, which is the worst possible failure for a tool whose entire job is to say "clean".
set -uo pipefail
# Source BEFORE the cd, so the path is relative to this script rather than the caller.
. "$(dirname "$0")/secret-patterns.sh"
cd "$(dirname "$0")/.."

MODE="${1:-tree}" # tree | history | selftest

# The credential classes, their synthetic samples and the selftest live in
# scripts/secret-patterns.sh — shared with scripts/image-secret-scan.sh so the two scanners
# cannot drift apart. See that file for why every pattern is shaped the way it is.
NAMES=("${PTLN_SECRET_NAMES[@]}")
PATTERNS=("${PTLN_SECRET_PATTERNS[@]}")

# Paths that legitimately hold token-SHAPED strings: this scanner, its report, and test fixtures.
# Listed explicitly rather than as a broad glob — a wide exclude is how a real leak gets skipped.
EXCLUDE='^(scripts/secret-scan\.sh|scripts/secret-patterns\.sh|docs/secret-scan-report\.md|.*\.test\.ts|.*_test\.go)$'

scan_tree() {
  for i in "${!NAMES[@]}"; do
    while IFS= read -r hit; do
      file="${hit%%:*}"
      [[ "$file" =~ $EXCLUDE ]] && continue
      line="${hit#*:}"; line="${line%%:*}"
      printf '%s\t%s:%s\n' "${NAMES[$i]}" "$file" "$line"
    done < <(git grep -I -n -E -e "${PATTERNS[$i]}" -- . 2>/dev/null || true)
  done
}

# History streams every diff ONCE and attributes hits to the commit that introduced them. One pass
# rather than one per pattern: eleven passes over 1800 commits is minutes of nothing, and a scan
# nobody runs is not a control.
scan_history() {
  local combined=""
  for p in "${PATTERNS[@]}"; do combined+="${combined:+|}(${p})"; done
  # A PRINTABLE sentinel, not %x00: the NUL byte did not survive awk's line matching and every
  # finding came back with an empty commit and date — a history scan that cannot say WHEN or WHERE
  # a secret entered is not doing its job. Caught because the first run's output had blank columns.
  git log --all -p --no-color --format='@@PTLN_COMMIT %H %ad' --date=short \
    | awk -v pat="$combined" '
        /^@@PTLN_COMMIT / { commit=$2; date=$3; next }
        /^\+\+\+ / { file=substr($0,7); next }
        /^\+/ && $0 ~ pat { print commit "\t" date "\t" file }
      ' \
    | sort -u
}

selftest() { ptln_secret_selftest; }

case "$MODE" in
  tree)     selftest >/dev/null || { echo "REFUSING to report: the scanner failed its own selftest." >&2; selftest >&2; exit 3; }; scan_tree ;;
  history)  selftest >/dev/null || { echo "REFUSING to report: the scanner failed its own selftest." >&2; selftest >&2; exit 3; }; scan_history ;;
  selftest) selftest ;;
  *) echo "usage: secret-scan.sh [tree|history|selftest]" >&2; exit 2 ;;
esac
