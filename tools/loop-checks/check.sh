#!/bin/sh
# One check, in the container of tools/loop-checks/Dockerfile: go, relay, mobile or push.
# The checkout's node_modules are built for the host, so a copy of the sources uses the image's.
set -eu
root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
copy() { (cd "$root" && tar --exclude=node_modules --exclude=.wrangler --exclude=mobile/ios --exclude=mobile/android -cf - "$@") | tar -xf - -C "$work"; }
# Links to each package, in a folder of its own: the tools write their caches beside them.
modules() { mkdir -p "$work/$2/node_modules" && for m in "/opt/checks/$1/node_modules"/* "/opt/checks/$1/node_modules"/.bin; do ln -s "$m" "$work/$2/node_modules/"; done; }
case "$1" in
go)
	cd "$root" && go build ./... && go vet ./... && test -z "$(gofmt -l $(git ls-files '*.go'))"
	go test -count=1 $([ ! -d internal/mailbox ] || echo ./internal/mailbox/...) ./internal/clispec/... ./internal/remote/... ./internal/relayserver/... ./internal/gatewayjoin/... ./internal/jobs/...
	go test -count=1 -run 'Remote|Relay|Mailbox|Outbox|Push|Transcript|Phone|Chat|Contract|Spec|ManPage|Surface' . && go run ./cmd/gc-surface -check ;;
mobile)
	copy mobile relay internal testdata 2>/dev/null || copy mobile relay internal
	modules mobile mobile
	modules relay relay
	cd "$work/mobile" && npx tsc --noEmit && npx vitest run ;;
relay | push)
	copy relay internal mobile
	[ ! -d "$root/push" ] || copy push
	modules relay relay
	modules mobile mobile
	[ ! -d "$work/push" ] || modules relay push
	cd "$work/$1" && { [ "$1" != relay ] || npm run -s build:pwa; } && npx tsc --noEmit && WRANGLER_LOG_PATH="$work/w.log" npx vitest run ;;
*) echo "usage: $0 go|relay|mobile|push" >&2; exit 2 ;;
esac
