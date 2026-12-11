# Contributing

The public repository is [partyline-sh/cli](https://github.com/partyline-sh/cli): the Go CLI and
the relay. It is replaced by a generated snapshot at each release, so open an issue before you
send a patch; a pull request there is overwritten by the next snapshot. The website and the phone
app are in separate, private repositories.

## Build from source

You need Go, at the version in `go.mod` (an older toolchain fetches it).

```sh
git clone https://github.com/partyline-sh/cli.git
cd cli

go build -o partyline .     # one binary; the repo root is package main
./partyline version         # prints "dev" from a source build; releases stamp the real version
                            # (`make build` is the same build, into bin/ptln)
```

`ptln`, the command the docs use, is a symlink to the `partyline` binary. The installer
(`scripts/install.sh`) creates it. For a source build, create it yourself:
`ln -s "$PWD/partyline" ~/.local/bin/ptln`.

CI's `Source build (clean clone)` job clones the commit into an empty directory, with empty Go
caches, and runs the two build commands above as written. If you change how the CLI is built,
change these lines too.

## Checks

Run these before you open a pull request. CI runs the same commands.

| Command | Runs |
|---|---|
| `make check-go` | `gofmt -l .` (must print nothing), `go build`, `go vet`, `go test`, `GOOS=linux go vet` (macOS-only code must be build-tagged), and the generated-file check |
| `make relay-deps`, then `make check-relay` and `make check-pwa` | in `relay/` (Node 22): typecheck, vitest, the Go relay conformance suite, then Playwright against local Wrangler |
| `make surface-check` | fails if a generated file (`docs/reference/`, the generated part of `docs/partyline.1`) is stale or edited by hand |
| `make docs-audit` | lists commands and variables no doc covers, and docs that name code that does not exist. CI runs the strict form: `go run ./cmd/gc-surface -audit -strict` |
| `scripts/secret-scan.sh selftest`, then `scripts/secret-scan.sh tree` | credential-shaped values in tracked files |

After changing `internal/clispec/registry.go`, run `make surface-gen` and commit the result.

`tools/loop-checks/check.sh go|relay|conformance` runs a subset in the container built from
`tools/loop-checks/Dockerfile`, with no network.

## Private words

Names of people, clients, machines and private projects must not be committed.
`ptln private-words` keeps a list outside the working tree and checks what a commit adds.

```sh
make hooks                     # install the pre-commit and commit-msg hooks in this clone
ptln private-words suggest     # candidates found on your machine; --write adds them to your list
```

Your list is `~/.partyline/private-words`. Findings are masked. A line that must keep a listed
word carries `private-words:allow`. CI checks pull requests from branches of this repository
against the maintainers' list; a pull request from a fork has no access to that list, so a
maintainer runs the check before merging it.

## Rules a change must keep

**partyline never commits your repository.** A fact is written into the working tree and left for
the person to commit with the change that taught it. Whether a directory is the user's repo or a
partyline-owned clone is decided by its LOCATION (`isRepoLocalMemory`), never by a flag a caller
could forget to pass. A patch that makes `ptln` commit, push or rewrite history in someone's
repository is rejected. The one exception: when a loop batch step built by a contractor passes its
review, partyline commits that step in the batch's checkout. It never pushes and never commits
memory.

**A fact needs evidence; a guess becomes a question.** `ptln memory build` records only what it can
cite and turns everything else into an open `question`. The write-time gate refuses host state,
machine config and work-item status. Do not weaken either to make a seed look fuller: wrong claims
in memory mislead every later session.

**The chat never types into a box someone is using.** The wake line goes only into a pane no client
is viewing, whose session is not working and whose input box is empty (`chat_tmux.go`). A change
that relaxes any of the three is rejected.

## Tests

Write the test that fails if the behaviour is wrong — then **prove it fails**. Break the code on
purpose, watch the test go red, put it back. A surprising share of tests pass for reasons unrelated
to what they claim to check, and mutating is the only cheap way to find out.

Real examples from this codebase, all caught by mutating and none by reading:

- A secret scanner that reported "clean" while detecting 4 of 9 planted canaries.
- An advisory-check test that passed because it exercised a different code path than the one named.
- A tenancy test that passed with the wall removed, because the function's `try/catch` swallowed the
  failure — assert the positive, not the absence of the negative.

## Pull requests

Open pull requests against `main`. Explain **why**, not what — the diff already says what. If you made a judgement call, say what you
considered and rejected; that is the part a reviewer cannot reconstruct.

State what you did not verify. "I could not test this on Linux" is useful. Silence reads as
"verified" and gets trusted.

Small and focused beats large and complete. Two reviewable PRs are better than one that has to be
taken on faith.

## Style

Match the file you are in. Keep files under roughly 200 lines and decompose rather than growing them.
Comments explain *why* — the code already says what it does, and a comment restating it is a comment
that will drift.
