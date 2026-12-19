#!/bin/sh
# partyline installer.
#   curl -fsSL https://partyline.sh/install.sh | sh
#
# Downloads the latest release for your OS/arch from GitHub Releases, VERIFIES the
# cosign signature over checksums.txt, verifies the archive against that (now trusted)
# checksums.txt, and only then unpacks and installs.
#
# FAIL CLOSED is the whole point. Every verification failure — a missing signature
# asset, a missing cosign, a bad signature, a checksum mismatch — aborts before
# anything is written to disk, and prints the commands to check by hand. A signature
# that is looked at and then shrugged off on error is worse than no signature at all:
# it advertises a guarantee that isn't there.
set -eu

REPO="partyline-sh/cli" # where the release ASSETS live (public)

# The trust root, and deliberately NOT configurable: the signing identity is
# partyline's release workflow in the SOURCE repo, which is what the keyless
# certificate records. Everything else below can be pointed elsewhere for testing or
# mirroring precisely because it doesn't have to be trusted — a mirror still has to
# serve bytes signed by this identity or the install aborts.
IDENTITY_REPO="partyline-sh/partyline"
IDENTITY_WORKFLOW=".github/workflows/release.yml"
OIDC_ISSUER="https://token.actions.githubusercontent.com"

BIN="partyline"

# Overridable endpoints (mirrors, air-gapped copies, and the test suite). Pointing these
# somewhere else does NOT weaken anything: whatever they serve still has to carry a signature
# from IDENTITY_REPO's release workflow, or the install aborts.
#
# There is deliberately no knob for WHICH cosign runs, and none for skipping verification. A
# documented "use this binary instead" variable is a documented bypass — the first thing anyone
# blocked by a failed check would reach for, and the first thing an attacker would suggest.
# cosign is taken from PATH like any other tool, and then has to PROVE it is a real verifier
# (see the negative control below) before its "Verified OK" is believed.
API_URL="${PARTYLINE_INSTALL_API_URL:-https://api.github.com/repos/$REPO/releases/latest}"
LIST_URL="${PARTYLINE_INSTALL_LIST_URL:-https://api.github.com/repos/$REPO/releases?per_page=30}"
DL_BASE="${PARTYLINE_INSTALL_BASE_URL:-https://github.com/$REPO/releases/download}"

# --- detect platform ---
os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$arch" in
  x86_64 | amd64) arch="amd64" ;;
  arm64 | aarch64) arch="arm64" ;;
  *) echo "partyline: unsupported architecture: $arch" >&2; exit 1 ;;
esac
case "$os" in
  darwin | linux) ;;
  *) echo "partyline: unsupported OS: $os (macOS and Linux only)" >&2; exit 1 ;;
esac

# --- resolve version ---
if [ -n "${PARTYLINE_VERSION:-}" ]; then
  ver="$PARTYLINE_VERSION"
else
  latest_json=$(curl -fsSL "$API_URL") || latest_json=""
  ver=$(printf '%s' "$latest_json" \
    | grep '"tag_name"' | head -1 | sed -E 's/.*"tag_name": *"([^"]+)".*/\1/')

  # A version can be published for some platforms before others: when Apple notarization refuses,
  # the release goes out Linux-only and macOS is added to it later. If the latest release LISTS its
  # assets and none is for this platform, install the newest stable release that has one, rather than
  # 404 on a tarball that does not exist yet. A response with no asset list (a minimal mirror) is
  # trusted as before. Prereleases and drafts are never chosen by the fallback.
  want="_${os}_${arch}.tar.gz\""
  if [ -n "${ver:-}" ] && printf '%s' "$latest_json" | grep -q '"assets"' \
     && ! printf '%s' "$latest_json" | grep -qF "$want"; then
    older=$(curl -fsSL "$LIST_URL" 2>/dev/null | tr ',' '\n' | awk -v want="$want" '
      /"tag_name"/ { t = $0; sub(/.*"tag_name": *"/, "", t); sub(/".*/, "", t); tag = t; skip = 0; next }
      /"draft": *true/ || /"prerelease": *true/ { skip = 1; next }
      index($0, want) && !skip && tag != "" { print tag; exit }') || older=""
    if [ -n "$older" ] && [ "$older" != "$ver" ]; then
      echo "partyline: $ver has no ${os}/${arch} build yet — installing $older, the newest release that has one" >&2
      ver="$older"
    fi
  fi
fi
[ -n "${ver:-}" ] || { echo "partyline: could not determine latest release" >&2; exit 1; }
num=${ver#v}

tarball="${BIN}_${num}_${os}_${arch}.tar.gz"
base="$DL_BASE/$ver"
identity="https://github.com/$IDENTITY_REPO/$IDENTITY_WORKFLOW@refs/tags/$ver"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# How to do by hand exactly what this script just failed to do. Printed on EVERY
# verification failure, because "it didn't work" with no next step is how people end
# up piping an unverified binary into their shell out of frustration.
manual_steps() {
  cat >&2 <<EOF

  Nothing was installed. To check this release by hand:

    curl -fLO $base/$tarball
    curl -fLO $base/checksums.txt
    curl -fLO $base/checksums.txt.sigstore.json

    # cosign 3.x:
    cosign verify-blob checksums.txt \\
      --bundle checksums.txt.sigstore.json \\
      --certificate-oidc-issuer $OIDC_ISSUER \\
      --certificate-identity $identity
    # cosign 2.x: add --new-bundle-format to the command above.

    # then, only if that printed "Verified OK":
    shasum -a 256 -c checksums.txt --ignore-missing   # or: sha256sum -c

  Full instructions: https://partyline.sh/docs#verify-a-release-yourself
  If you believe this is a false alarm, please report it:
    https://github.com/$REPO/issues
EOF
}

die() {
  echo "partyline: $1" >&2
  manual_steps
  exit 1
}

# sha256_of <file> — the hash, or empty when neither tool exists. macOS ships `shasum`, most Linux
# ships `sha256sum`, and a stripped container may have only one; "installs everywhere" means
# assuming either by name is a bug. An empty result is treated as a verification FAILURE by every
# caller, never as a pass.
sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" 2>/dev/null | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" 2>/dev/null | awk '{print $1}'
  else
    echo ""
  fi
}

fetch() { # fetch <asset> — into $tmp, aborting with the asset named
  curl -fsSL "$base/$1" -o "$tmp/$1" \
    || die "could not download $1 from $base — the release is missing an asset needed to verify it, so the install was NOT completed."
}

# --- locate cosign ---
# Not having cosign is a hard stop, not a downgrade to "install it anyway". Saying
# "signature verification skipped" and continuing is the exact failure mode this
# script exists to prevent.
# NOT HAVING COSIGN USED TO END THE INSTALL, AND ALMOST NOBODY HAS COSIGN.
#
# The reasoning above stands: "signature verification skipped" and carrying on is exactly what this
# script exists to prevent. But refusing is not free either — a one-line installer that stops for
# every person without a tool they have never heard of is an installer most people never complete,
# and the ones who push through do it by copying commands they cannot check. Neither outcome is
# security; the first is just a failure someone else absorbs.
#
# So the DEPENDENCY is removed rather than the GUARANTEE. cosign is a single static binary published
# for every platform this script supports, and its hashes are pinned below. Fetched, hash-checked,
# used, discarded. The signature is still verified by real cosign; nothing is downgraded.
#
# WHY A PINNED HASH IS ENOUGH HERE: it is exactly as trustworthy as this script, and this script is
# already the thing you are trusting — it arrives over TLS from partyline.sh and decides what gets
# installed. A hash written inside it cannot be weaker than the file containing it. What it does buy
# is that a compromised or swapped cosign release cannot slip in unnoticed: the hash stops matching
# and the install aborts.
#
# UPDATING: bump COSIGN_VERSION and all four hashes together, from
# https://github.com/sigstore/cosign/releases/download/v<VER>/cosign_checksums.txt
# A stale or wrong pin fails CLOSED — the install stops rather than running an unverified verifier.
# The URL is overridable; the HASH is not. Pointing this at a mirror or an air-gapped copy cannot
# weaken anything — whatever it serves still has to match the pin below or the install aborts. That
# is the same argument the release endpoints above are overridable under, and it is what lets the
# test suite exercise this path without reaching GitHub.
COSIGN_BASE_URL="${PARTYLINE_INSTALL_COSIGN_BASE_URL:-https://github.com/sigstore/cosign/releases/download}"
COSIGN_VERSION="v3.0.2"
cosign_sha() {
  case "$1" in
    linux-amd64)  echo "46dbdcb5467a3dfec2526923d0b3365e40c8d9dc00ec23d5aca3437449e8cbfd" ;;
    linux-arm64)  echo "17fd784737ca54d7d8a343c82da6c5d6dbdee971e66644d923d1b057fb97d7ed" ;;
    darwin-amd64) echo "0fc2b6f16b900abdfda3153b11fc435a8cbe3830e8e820fe8ad5fe4149a5b472" ;;
    darwin-arm64) echo "3823b044de184da21e300bc5e20dd29d3fa9243af3ba70c4a5da1712f3385d46" ;;
    *) echo "" ;;
  esac
}

COSIGN=$(command -v cosign 2>/dev/null || true)
if [ -z "$COSIGN" ]; then
  want=$(cosign_sha "$os-$arch")
  if [ -n "$want" ]; then
    echo "partyline: cosign is not installed — fetching a pinned copy to verify this release..." >&2
    if curl -fsSL "$COSIGN_BASE_URL/$COSIGN_VERSION/cosign-$os-$arch" -o "$tmp/cosign" 2>/dev/null; then
      got=$(sha256_of "$tmp/cosign")
      if [ -n "$got" ] && [ "$got" = "$want" ]; then
        chmod +x "$tmp/cosign"
        COSIGN="$tmp/cosign"
        echo "partyline: cosign $COSIGN_VERSION verified against its pinned hash" >&2
      else
        # A MISMATCH IS NEVER "carry on without it". Whatever was served is not the cosign we
        # pinned, and the correct response to an unexpected verifier is to stop.
        echo "partyline: the cosign binary served did not match its pinned hash." >&2
        echo "           Refusing to verify this release with an unverified verifier." >&2
        manual_steps
        exit 1
      fi
    fi
  fi
fi
if [ -z "$COSIGN" ]; then
  echo "partyline: cosign is not installed and a pinned copy could not be fetched," >&2
  echo "           so this release's signature cannot be verified." >&2
  echo "           Install it and re-run — it is a single binary:" >&2
  echo "             brew install cosign" >&2
  echo "             # or: https://docs.sigstore.dev/cosign/system_config/installation/" >&2
  echo "           Refusing to install unverified binaries." >&2
  manual_steps
  exit 1
fi
"$COSIGN" version >/dev/null 2>&1 \
  || die "'$COSIGN' is not a working cosign binary — cannot verify the release signature."

echo "partyline: downloading $ver ($os/$arch)..."
fetch "$tarball"
fetch "checksums.txt"

# --- verify the cosign signature over checksums.txt ---
# cosign changed formats mid-flight, so pick the command shape this cosign speaks:
#   2.4–2.x  reads the Sigstore bundle, but only with --new-bundle-format
#   3.x      reads the bundle and REMOVED the flag (and detached blob verification)
#   ≤2.3     has no bundle support for this format; use the detached .sig + .pem
# Releases publish all three assets for exactly this reason. Detected from the flags
# the installed cosign advertises rather than from a parsed version string.
cosign_help=$("$COSIGN" verify-blob --help 2>&1 || true)
if printf '%s' "$cosign_help" | grep -q -- '--new-bundle-format'; then
  fetch "checksums.txt.sigstore.json"
  set -- --bundle "$tmp/checksums.txt.sigstore.json" --new-bundle-format
elif printf '%s' "$cosign_help" | grep -q -- '--signature'; then
  fetch "checksums.txt.sig"
  fetch "checksums.txt.pem"
  set -- --signature "$tmp/checksums.txt.sig" --certificate "$tmp/checksums.txt.pem"
else
  fetch "checksums.txt.sigstore.json"
  set -- --bundle "$tmp/checksums.txt.sigstore.json"
fi

echo "partyline: verifying signature (signer: $identity)..."
if ! "$COSIGN" verify-blob "$tmp/checksums.txt" "$@" \
      --certificate-oidc-issuer "$OIDC_ISSUER" \
      --certificate-identity "$identity" >"$tmp/cosign.log" 2>&1; then
  sed 's/^/           cosign: /' "$tmp/cosign.log" >&2 || true
  die "SIGNATURE VERIFICATION FAILED for checksums.txt of $ver.
           The checksums file is not signed by $identity.
           That means these bytes did not come out of partyline's release pipeline
           at this tag — treat this download as untrusted."
fi

# NEGATIVE CONTROL. A verifier that says "Verified OK" to everything is indistinguishable from
# a real one on the happy path, and it is exactly what a bypass looks like — a stub named
# `cosign` earlier on PATH, an alias, a wrapper someone was told to install to "fix" a failed
# check. So before the success above is believed, make this cosign reject a copy of the same
# file with a line appended. If it does not, the check above proved nothing and we stop.
# (Appending a line, rather than editing one, cannot accidentally be a no-op.)
cp "$tmp/checksums.txt" "$tmp/negative-control.txt"
echo "0000000000000000000000000000000000000000000000000000000000000000  not-a-real-file.tar.gz" \
  >> "$tmp/negative-control.txt"
if "$COSIGN" verify-blob "$tmp/negative-control.txt" "$@" \
      --certificate-oidc-issuer "$OIDC_ISSUER" \
      --certificate-identity "$identity" >/dev/null 2>&1; then
  die "the cosign on this machine ($COSIGN) ACCEPTED a deliberately altered checksums.txt.
           It is not verifying anything, so the signature check above means nothing — this is
           not a working cosign. Refusing to install on the strength of a check that passes
           on any input."
fi

echo "partyline: signature verified"

# --- verify the archive against the now-trusted checksums.txt ---
(
  cd "$tmp"
  line=$(grep " $tarball\$" checksums.txt || true)
  [ -n "$line" ] || {
    echo "partyline: $tarball is not listed in the signed checksums.txt for $ver — refusing to install it." >&2
    exit 1
  }
  want=${line%% *}
  got=$(sha256_of "$tarball")
  [ -n "$got" ] || {
    echo "partyline: no sha256 tool available (sha256sum or shasum) — cannot verify the download." >&2
    exit 1
  }
  [ "$want" = "$got" ] || {
    echo "partyline: CHECKSUM MISMATCH for $tarball" >&2
    echo "           signed checksums.txt says: $want" >&2
    echo "           the file we downloaded is: $got" >&2
    exit 1
  }
) || { manual_steps; exit 1; }
echo "partyline: checksum verified"

tar -xzf "$tmp/$tarball" -C "$tmp" \
  || die "could not unpack $tarball (it verified, but the archive is unreadable)."
[ -f "$tmp/$BIN" ] || die "$tarball does not contain a '$BIN' binary."

# --- choose install dir: prefer a writable dir that's already on PATH (so the
# command actually resolves), else fall back to ~/.local/bin with a PATH hint ---
dir="${PARTYLINE_INSTALL_DIR:-}"
needs_sudo=0
no_sudo_note=0
shell_hint=0
if [ -z "$dir" ]; then
  for cand in /usr/local/bin /opt/homebrew/bin; do
    case ":$PATH:" in *":$cand:"*) [ -w "$cand" ] && { dir="$cand"; break; } ;; esac
  done
fi
# Nothing writable on PATH. Prefer /usr/local/bin, ESCALATING IF WE CAN, because that directory is
# on root's PATH as well as yours — and ~/.local/bin is not.
#
# That asymmetry is not academic. `ptln server install` writes a system directory and tells you to
# re-run under sudo when it cannot; an operator who did exactly that got
#
#   sudo: ptln: command not found
#
# because the binary was in ~/.local/bin. Installing where both PATHs can see it removes the whole
# class of problem instead of documenting it.
#
# Falls back to ~/.local/bin when there is no sudo at all, which is the correct answer on a machine
# where you are not an administrator — with a note saying what that costs.
if [ -z "$dir" ]; then
  if [ "$(id -u)" = 0 ] || [ -w /usr/local/bin ]; then
    dir=/usr/local/bin
  elif command -v sudo >/dev/null 2>&1; then
    dir=/usr/local/bin
    needs_sudo=1
  else
    dir="$HOME/.local/bin"
    no_sudo_note=1
  fi
fi
mkdir -p "$dir" 2>/dev/null || true

if ! install -m 0755 "$tmp/$BIN" "$dir/$BIN" 2>/dev/null; then
  echo "partyline: writing $dir requires sudo"
  sudo install -m 0755 "$tmp/$BIN" "$dir/$BIN"
fi

# The macOS menu bar companion rides in the same archive (darwin only — linux archives have no
# tray binary, so this whole block is skipped there). Without copying it out, the tray shipped in
# the release and still never reached the machine: the archive had it, the installer didn't take it.
if [ -f "$tmp/ptln-tray" ]; then
  if ! install -m 0755 "$tmp/ptln-tray" "$dir/ptln-tray" 2>/dev/null; then
    sudo install -m 0755 "$tmp/ptln-tray" "$dir/ptln-tray" 2>/dev/null || true
  fi
fi

if [ -f "$tmp/ptln-show" ]; then
  install -m 0755 "$tmp/ptln-show" "$dir/ptln-show" 2>/dev/null ||
    sudo install -m 0755 "$tmp/ptln-show" "$dir/ptln-show" || die "could not install ptln-show"
fi

# macOS quarantine: we no longer strip com.apple.quarantine.
#
# The old installer deleted the com.apple.quarantine xattr, which is a Gatekeeper bypass —
# it tells macOS "don't assess this" on precisely the binaries a user has the least
# ability to inspect. Two reasons it's gone:
#   1. It bought nothing here. Quarantine is applied by the DOWNLOADING app (browsers,
#      via LSFileQuarantineEnabled); curl and tar don't set it, so on the curl|sh path
#      the attribute is not there to remove and the deletion was a silent no-op.
#   2. Where it WOULD have applied, removing it is exactly wrong. The binaries are
#      Apple-notarized (see `notarize:` in .goreleaser.yaml), so a quarantined copy
#      passes Gatekeeper's check on its own merits. Stripping the attribute instead
#      skips that check — which would have let a swapped, unnotarized binary run just
#      as happily. Keeping it means Apple's check and our cosign check both apply.
# If a future path does attract quarantine and Gatekeeper blocks a notarized binary,
# fix the notarization, don't re-add the strip.

# `ptln` short alias → the same binary (this is the command shown everywhere).
if ! ln -sf "$BIN" "$dir/ptln" 2>/dev/null; then
  sudo ln -sf "$BIN" "$dir/ptln" 2>/dev/null || true
fi

# Use the known $ver, not `$BIN version` — the latter prints a second "up to date" line
# (a network check) that gets mangled into this message.
echo "partyline: installed $ver to $dir/$BIN — run it with: ptln (opens your session manager)"
# Install the man page into a writable manpath so `man ptln` works (best-effort; the binary
# knows how — see `ptln man install`). Silent on failure; `ptln man` always works regardless.
"$dir/$BIN" man install >/dev/null 2>&1 || true
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "partyline: ⚠ $dir is not on your PATH — add it:  export PATH=\"$dir:\$PATH\"" ;;
esac
# A DIFFERENT partyline elsewhere on the system shadows the one just installed.
#
# DELETED, NOT UPDATED (operator's call, 2026-08-31). The previous behaviour wrote the new bytes
# over the shadowing copy too, but two copies drift and — the case that decided it — under
# `sudo ptln update` root's PATH cannot see the user's ~/.local/bin at all, so the stale copy
# survived every upgrade and kept winning the user's interactive PATH. One canonical binary.
#
# Only a file that identifies itself as partyline is removed. Anything else on PATH under that
# name is somebody else's program and is left alone with a warning. Under sudo, the invoking
# user's private bin dirs are checked explicitly, because they are exactly what root's PATH hides.
# ---- retire_shadows (extracted verbatim by install_script_test.go) ----
retire_shadow_dir() {
  d="$1"
  [ "$d" = "$dir" ] && return 0
  probe=""
  if [ -x "$d/partyline" ]; then probe="$d/partyline"
  elif [ -x "$d/ptln" ]; then probe="$d/ptln"
  fi
  if [ -n "$probe" ]; then
    if "$probe" --version 2>/dev/null | grep -qi partyline || \
       "$probe" version 2>/dev/null | grep -qi partyline; then
      rm -f "$d/partyline" "$d/ptln" 2>/dev/null || sudo rm -f "$d/partyline" "$d/ptln" 2>/dev/null || {
        echo "partyline: ⚠ could not remove the old copy at $d — it may keep running instead of"
        echo "           the one just installed. Remove it yourself, or fix your PATH order."
        return 0
      }
      echo "partyline: removed old copy in $d (it shadowed the new install)"
    else
      echo "partyline: ⚠ another 'partyline' at $probe is not this program — left alone."
      echo "           If it wins your PATH, the one just installed will not run."
    fi
  fi
  # a dangling ptln -> partyline alias left behind by an earlier cleanup
  if [ -L "$d/ptln" ] && [ ! -e "$d/ptln" ]; then
    case "$(readlink "$d/ptln")" in
      partyline|*/partyline) rm -f "$d/ptln" 2>/dev/null || true ;;
    esac
  fi
}
retire_shadows() {
  # Only when the new install is itself on PATH. If it is not, nothing is being shadowed: the copy
  # already on PATH is the only `ptln` the user can reach, and deleting it leaves them with none.
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) echo "partyline: left the existing copy on your PATH alone — $dir is not on PATH, so it shadows nothing"; return 0 ;;
  esac
  old_ifs=$IFS; IFS=:
  for d in $PATH; do
    IFS=$old_ifs
    [ -n "$d" ] && retire_shadow_dir "$d"
    IFS=:
  done
  IFS=$old_ifs
  # under sudo, the invoking user's own bin dirs — invisible on root's PATH, first on theirs
  if [ -n "${SUDO_USER:-}" ]; then
    sudo_home=$(eval echo "~$SUDO_USER" 2>/dev/null || true)
    if [ -n "$sudo_home" ] && [ -d "$sudo_home" ]; then
      retire_shadow_dir "$sudo_home/.local/bin"
      retire_shadow_dir "$sudo_home/bin"
    fi
  fi
}
# ---- end retire_shadows ----
retire_shadows

# Unconditional: the installer cannot see the calling shell's command hash. When an earlier
# copy lived elsewhere (deleted by retire_shadows, or by hand), bash/zsh keep trying the old
# path — "No such file or directory" right after a successful install. The one-line reminder
# is cheaper than that dead end.
echo "partyline: if 'ptln' says No such file or an old version, your shell cached the old"
echo "           location — run: hash -r   (bash/zsh; or open a new terminal)"
