# The gates, in one place, so a contributor and CI run the same commands.
#
# Until now there was no Makefile and no CI gate on pull requests, which meant "the checks" were
# whatever the last person remembered to type. Both halves of that are fixed: .github/workflows/ci.yml
# runs these on every pull request, and this file is what a human runs before opening one.

# The website checkout the docs generator reads (llms.txt, llms-full.txt, the docs pages). Inside
# the monorepo it is web/ and needs no setting; after the split, point it at a partyline-sh/web
# checkout: make surface-gen WEB_ROOT=../web. Without either, only the CLI's artifacts are handled.
WEB_ROOT ?=
SURFACE = go run ./cmd/gc-surface $(if $(WEB_ROOT),-web-root $(WEB_ROOT))

.PHONY: hooks check check-go check-web check-pwa check-card-browser surface-gen surface-check docs-audit llms-check fmt test build help

help:
	@echo "make check          every gate CI runs (go + web + relay)"
	@echo "make check-go       gofmt, build, vet, test, surface drift"
	@echo "make check-web      tsc, vitest, next build"
	@echo "make relay-deps     install pinned relay dependencies"
	@echo "make check-relay    relay Worker vitest suite (run relay-deps first)"
	@echo "make check-pwa      Playwright against local Wrangler and a machine double"
	@echo "make check-card-browser  hostile cards through the local page in headless Chromium; nothing may reach the network"
	@echo "make surface-gen    regenerate the derived reference + llms.txt + TS vocab"
	@echo "make surface-check  fail if any generated artifact was hand-edited or is stale"
	@echo "make docs-audit     diff the extracted surface against what the docs CLAIM to cover"
	@echo "make hooks          install the private-words git hooks in this clone (all its worktrees)"
	@echo "make llms-check     prove partyline.sh/llms-full.txt is served as plain text, byte-identical"
	@echo "                    (BASE=--local starts the local build instead of hitting production)"

check: check-go check-web check-relay check-pwa

# The private-words hooks (ptln private-words hook install), run by a ptln built from this checkout
# into the git common directory, so every worktree and every agent's commit uses the same one.
# Re-run after pulling a change to internal/privatewords: the built binary does not update itself.
hooks:
	@bin="$$(git rev-parse --path-format=absolute --git-common-dir)/ptln-hooks/ptln"; \
	go build -o "$$bin" . && "$$bin" private-words hook install --bin "$$bin"

# gofmt -l prints offenders and exits 0, so emptiness IS the assertion — hence the explicit test.
check-go:
	@unformatted=$$(gofmt -l . | grep -v '^$$' || true); \
	if [ -n "$$unformatted" ]; then echo "not gofmt'd:"; echo "$$unformatted"; exit 1; fi
	go build ./...
	go vet ./...
	go test ./...
	# The fleet runs on Linux. A darwin-only symbol referenced from an untagged file compiles
	# fine here and breaks there — which is exactly how the root package sat un-buildable on
	# Linux until CI first vetted it. Cross-vet catches that on a laptop, before the push.
	GOOS=linux GOARCH=amd64 go vet ./...
	$(SURFACE) -check

# `npm run build` is NOT optional and must not be dropped for speed: tsc cannot see the Next
# server/client boundary, and a violation there broke every deploy from PR #330 to #335 (#142).
check-web:
	@[ -d web ] || { echo "web/ not present: lives in partyline-sh/web — skipping check-web"; exit 0; }; \
	set -e; cd web && npx tsc --noEmit && npx vitest run && npm run build

# Epic D — the docs gap check. Prints a worklist, not a verdict: every undocumented item is a
# bounded task whose acceptance criterion is its own gap going to zero, which is the task shape that
# produces mergeable autonomous work. PHANTOMS (a doc naming code that does not exist) are the line
# to actually care about — those are actively misleading rather than merely missing.
docs-audit:
	@$(SURFACE) -audit

surface-gen:
	$(SURFACE) -gen

surface-check:
	$(SURFACE) -check

# The disk-level gates above cannot see an auth gate, a redirect, a wrong content type, or a box
# still serving a stale copy. This one does, because it speaks HTTP. Not part of `make check`: it
# needs a running site. `BASE=--local` starts the build in web/ and checks that; a URL checks a
# deployment (default: production). CI runs the --local form after `next build`.
llms-check:
	@[ -x scripts/check-llms-full.sh ] || { echo "scripts/check-llms-full.sh not present: lives in partyline-sh/web — skipping llms-check"; exit 0; }; \
	scripts/check-llms-full.sh $(BASE)

fmt:
	gofmt -w .

test:
	go test ./...
	@[ ! -d web ] || (cd web && npx vitest run)

build: remote-theme
	go build -o bin/ptln .

.PHONY: relay-deps check-relay
.PHONY: remote-theme
remote-theme:
	go run ./cmd/remote-theme

relay-deps: remote-theme
	cd relay && npm ci --no-audit --no-fund
	cd relay && PLAYWRIGHT_BROWSERS_PATH=0 npx playwright install --only-shell chromium
	cd relay && npm run build:pwa
	cd relay/deploy && npm ci --ignore-scripts --no-audit --no-fund

check-pwa:
	# A free port per run: CI runners share a host, and a fixed port collides between two jobs.
	cd relay && PORT=$$(node -e 'const s=require("net").createServer().listen(0,()=>{console.log(s.address().port);s.close()})') && \
		PWA_ORIGIN=http://localhost:$$PORT PLAYWRIGHT_BROWSERS_PATH=0 WRANGLER_LOG_PATH=.wrangler/logs/playwright.log npm run test:pwa

# Cards in a real browser (card_browser_test.go): hostile cards served by the local page server,
# opened in headless Chrome or Chromium, with recorders on loopback TCP and UDP that nothing may
# reach. It uses Playwright's Chromium from make relay-deps, or PARTYLINE_TEST_CHROME, and SKIPS,
# saying so in the output, when it finds no browser.
check-card-browser:
	PARTYLINE_BROWSER_TEST=1 go test -count=1 -run '^TestCardBrowserReachesNoNetwork$$' -v .

check-relay:
	node --test relay/scripts/worker-ready.test.mjs
	cd relay && npm run typecheck
	cd relay && WRANGLER_LOG_PATH=.wrangler/logs/vitest.log npm test
	node scripts/selfhost-assets.mjs --check
	node relay/scripts/conformance.mjs

.PHONY: selfhost-assets
selfhost-assets: remote-theme
	cd relay && npm run build:pwa
	node scripts/selfhost-assets.mjs
