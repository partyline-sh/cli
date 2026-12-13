# Shared credential-class catalogue. Sourced, never executed.
#
# ONE COPY, DELIBERATELY. Two scanners now ask the same question of two different surfaces — the
# git history (scripts/secret-scan.sh, "what becomes public when the REPO flips") and a built
# container image (scripts/image-secret-scan.sh, "what becomes public when the PACKAGE flips").
# A second hand-maintained copy of these eleven regexes would drift, and the direction it drifts is
# always the same: the copy nobody edits reports CLEAN. So the patterns, their synthetic samples,
# and the selftest that proves each pattern still matches its own sample all live here.
#
# Every pattern rule from the original scanner still applies:
#   - No `\b` anywhere. It is not portable in the ERE `git grep` and `grep -E` use. A leading
#     word boundary is spelled ([^A-Za-z0-9_]|^).
#   - High-signal provider prefixes only. A match should BE a credential, not a guess — a scanner
#     that cries wolf is one people learn to ignore, which is indistinguishable from not having one.
#   - Samples are fake by construction: a structurally valid prefix plus filler. They match the
#     pattern and authenticate nowhere.

PTLN_SECRET_NAMES=(
  aws-access-key
  github-token
  slack-bot-token
  slack-app-token
  stripe-live-key
  anthropic-key
  openai-key
  resend-key
  posthog-key
  private-key-block
  jwt-service-role
)
PTLN_SECRET_PATTERNS=(
  'AKIA[0-9A-Z]{16}'
  '([^A-Za-z0-9_]|^)(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{50,})'
  'xox[baprs]-[0-9A-Za-z-]{10,}'
  'xapp-[0-9]-[A-Z0-9]+-[0-9]+-[a-f0-9]{20,}'
  '([^A-Za-z0-9_]|^)(sk|rk)_live_[0-9A-Za-z]{20,}'
  'sk-ant-[A-Za-z0-9_-]{20,}'
  '([^A-Za-z0-9_-]|^)sk-(proj-)?[A-Za-z0-9]{32,}'
  '([^A-Za-z0-9_]|^)re_[A-Za-z0-9_]{20,}'
  '([^A-Za-z0-9_]|^)phc_[A-Za-z0-9]{30,}'
  '-----BEGIN [A-Z ]*PRIVATE KEY-----'
  'eyJhbGciOi[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{20,}'
)
# Each sample is written in two quoted halves that the shell joins: a host's push protection
# reads the file as text and would otherwise take these made-up values for live credentials.
PTLN_SECRET_SAMPLES=(
  'AKIA''IOSFODNN7EXAMPLE'
  'ghp_''000000000000000000000000000000000000'
  'xoxb''-0000000000-0000000000-aaaaaaaaaaaaaaaaaaaa'
  'xapp''-1-A0000000000-0000000000-aaaaaaaaaaaaaaaaaaaaaaaa'
  'sk_l''ive_000000000000000000000000'
  'sk-a''nt-api03-0000000000000000000000000'
  'sk-p''roj-00000000000000000000000000000000'
  're_0''00000000000000000000000'
  'phc_''000000000000000000000000000000000'
  '----''-BEGIN RSA PRIVATE KEY-----'
  'eyJh''bGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.000000000000000000000000.111111111111111111111111'
)

# Every pattern must match its own sample AND no pattern may match a benign line. The second half
# matters as much as the first: a pattern loose enough to match ordinary code produces noise, and a
# noisy scanner is one people learn to ignore.
ptln_secret_selftest() {
  local fail=0 i
  local benign='const token = process.env.SLACK_BOT_TOKEN; // see docs/secrets.md for rotation'
  for i in "${!PTLN_SECRET_NAMES[@]}"; do
    if ! printf '%s\n' "${PTLN_SECRET_SAMPLES[$i]}" | grep -qE -e "${PTLN_SECRET_PATTERNS[$i]}"; then
      echo "FAIL ${PTLN_SECRET_NAMES[$i]}: pattern does not match its own sample — this class is silently OFF" >&2
      fail=1
    fi
    if printf '%s\n' "$benign" | grep -qE -e "${PTLN_SECRET_PATTERNS[$i]}"; then
      echo "FAIL ${PTLN_SECRET_NAMES[$i]}: pattern matches an ordinary line of code — too loose to trust" >&2
      fail=1
    fi
  done
  if [ "$fail" -eq 0 ]; then
    echo "selftest: all ${#PTLN_SECRET_NAMES[@]} classes match their sample and reject benign code"
  fi
  return "$fail"
}
