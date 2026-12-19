#!/bin/sh
# One check, in the container of tools/loop-checks/Dockerfile: go, relay, conformance, mobile or push.
# The checkout's node_modules are built for the host, so a copy of the sources uses the image's.
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
copy() { (cd "$root" && tar --exclude=node_modules --exclude=.wrangler --exclude=mobile/ios --exclude=mobile/android -cf - "$@") | tar -xf - -C "$work"; }
# Links to each package, in a folder of its own: the tools write their caches beside them.
modules() { mkdir -p "$work/$2/node_modules" && for m in "/opt/checks/$1/node_modules"/* "/opt/checks/$1/node_modules"/.bin; do ln -s "$m" "$work/$2/node_modules/"; done; }
# mobile/ and push/ move to their own repositories at the open-source split; until then they are
# here, and afterwards a check of either one in this tree has nothing to run.
absent() { echo "check.sh: $1/ not present: lives in $2 — nothing to check here"; exit 0; }
case "$1" in
go)
	cd "$root" && go build ./... && go vet ./... && test -z "$(gofmt -l $(git ls-files '*.go'))"
	go test -count=1 $([ ! -d internal/mailbox ] || echo ./internal/mailbox/...) ./internal/clispec/... ./internal/remote/... ./internal/relayserver/... ./internal/gatewayjoin/... ./internal/jobs/...
	go test -count=1 -run 'Remote|Relay|Mailbox|Outbox|Push|Transcript|Phone|Chat|Contract|Spec|ManPage|Surface' . && go run ./cmd/gc-surface -check ;;
mobile)
	[ -d "$root/mobile" ] || absent mobile partyline-sh/mobile
	copy mobile relay internal testdata 2>/dev/null || copy mobile relay internal
	modules mobile mobile
	modules relay relay
	cd "$work/mobile" && npx tsc --noEmit && npx vitest run ;;
conformance)
	# The shared Go relay suite against a fresh local Worker, as `make check-relay` ends.
	(cd "$root" && tar --exclude=node_modules --exclude=.wrangler --exclude=.git --exclude=.partyline-batch --exclude=mobile/ios --exclude=mobile/android -cf - .) | tar -xf - -C "$work"
	modules relay relay
	cd "$work/relay" && npm run -s build:pwa && cd "$work" && node relay/scripts/conformance.mjs ;;
relay | push)
	[ "$1" != push ] || [ -d "$root/push" ] || absent push partyline-sh/web
	# relay needs neither mobile/ nor push/; push imports from relay/ (client-address, package.json).
	copy relay internal
	[ ! -d "$root/mobile" ] || { copy mobile && modules mobile mobile; }
	[ ! -d "$root/push" ] || copy push
	modules relay relay
	[ ! -d "$work/push" ] || modules relay push
	cd "$work/$1" && { [ "$1" != relay ] || npm run -s build:pwa; } && npx tsc --noEmit && WRANGLER_LOG_PATH="$work/w.log" npx vitest run ;;
*) echo "usage: $0 go|relay|mobile|push" >&2; exit 2 ;;
esac
