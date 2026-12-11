# partyline architecture

One Go binary, no server. It holds the session manager, repo memory, chat and loops.

## The session manager (`llms_*.go`, `tmux_*.go`)

Every AI CLI writes its own session store on disk. The manager reads them all — claude, codex,
gemini, opencode, goose, antigravity — and presents one list, across directories and git worktrees.
Live sessions are hosted in tmux (`ptln tmux`), which is what lets them outlive the terminal they
were started in; the launcher is a client of that host, not the host itself. Deleting a session
moves its files to `~/.partyline/trash/<stamp>-<tool>-<id>/` with a manifest; nothing is unlinked.

## Repo-local memory (`memory_*.go`, `managed_block.go`)

A fact is one markdown file with YAML front-matter under `<repo>/memory/`. The store
(`memory_store.go`) has a single write path, `writeFact`, and the scope gate (`memory_gate.go`) sits
in it, so no caller — CLI, hook, harvest, build — can bypass it. Facts are mutable
(`memory_mutate.go`); the audit trail is git. Whether a directory is the user's repo or a
partyline-owned clone is decided by location (`isRepoLocalMemory`), and `memorySync` is a no-op
for the user's repo: **partyline never commits it.**

Two delivery paths, deliberately layered:

- **The file is the floor.** `memory_map.go` renders the facts into `AGENTS.md`, `CLAUDE.md` and
  `GEMINI.md` between managed markers (`managed_block.go`). Every engine reads its own file at
  session start with no hook, no trust grant and no partyline integration.
- **The hook is the enhancement.** `memory_hook.go` is the per-turn command every engine's
  pre-prompt hook runs; `memory_engines.go` installs it where that is safe (JSON configs) and
  prints it where it is not (codex's TOML), and reports trust state as observed: codex disables an
  untrusted hook silently, so its state is `unknown`, never assumed.

`memory_build.go` seeds and rebuilds: it derives only what it can cite and records everything that
would require intent as an open `question`. Derived facts carry a `derived` tag and a `topic:` tag,
which is what lets a rebuild update in place instead of appending, and what makes a human's facts
invisible to it. The one generated fact is the project `overview` (`memory_overview.go`), written by
`claude -p` with read-only tools when the repository has none, and never replaced once it exists.

Launch wiring: `prepareLaunchSpec` (`llms_mux.go`) runs on every launch path, new or resumed. It
strips wiring an older partyline wrote into a saved argv and adds the per-session Claude hooks
(`sessionSettings` in `keepgoing.go`): the memory refresh, capture, and the chat Stop hook. In a git
repository with no `memory/`, the refresh hook offers setup once per repository (`memory_offer.go`).

## Chat (`chat_*.go`)

A room on this machine. The message log is `~/.partyline/chat/room.jsonl`, append-only; member
state is `room.json`, replaced by rename. Every write takes the flock on `chat/.lock`
(`withChatLock`), because the room's screen, each member's hooks, its listener and `ptln chat send`
all write concurrently.

Delivery uses each engine's own mechanisms and never types into a busy input box:

- `chat_hook.go`: the Claude Stop hook blocks the stop with waiting messages as the reason; `ptln
  chat listen`, run by an idle Claude session as a background task, exits when a message arrives,
  and Claude Code wakes the session. Listeners exit when their session process is gone.
- `chat_tmux.go`: for a member with nothing listening, the room types one line, a pointer to `ptln
  chat read`, only into a pane no client is viewing, whose session is not working, and whose input
  box is empty. The screen check reads colours (`capture-pane -e`): hint text is dim, typed text is
  not.
- `chat_cmd.go`, `chat_input.go`, `chat_status.go`: the room's screen, line editor and per-member
  status lines. `chat_markdown.go` renders messages with goldmark.

## Loops (`loop_*.go`, `contractor*.go`, `watcher*.go`)

A run's state lives under `~/.partyline/loops/<id>/`, outside the repository, so the session being
reviewed cannot edit it from its checkout. `events.jsonl` is the record and the state is computed
from it (`loop_run.go`).

- **Rounds** (`loop_round.go`): the session (or a builder) says the work is ready; partyline runs
  the brief's checks in the repository through the person's login shell and direnv
  (`loop_checks.go`), then, if no check newly fails, the reviewers review it in parallel
  (`loop_review.go`). Rounds run detached (`ptln loop _round`).
- **Batches** (`loop_batch*.go`): ordered briefs reviewed as a set and approved once. Each step is
  built by builder contractors (`loop_builder*.go`); a step that passes is committed in the
  batch's checkout (`loop_builder_commit.go`), never pushed.
- **Contractors** (`contractor.go`): the builders, reviewers and arbiters a loop starts, each
  headless in a window of a second tmux session, recorded in `~/.partyline/contractors/`.
- **Decisions**: by default `ptln loop _decide` (`loop_decide.go`) approves a waiting brief or
  batch and has a model that did not build the work rule on a dispute, optionally with Jev's
  estimate (`loop_jev.go`). With Decisions set to "ask me", the person decides in the approval
  popup (`loop_gate_tui.go`), behind a four-digit code typed back from the screen.
- **Settings** (`loop_settings*.go`): builder, reviewer slots, failover, quality standard,
  decisions, arbiter, kept in `~/.partyline/settings.json` and copied into each new run's or
  batch's config. Usage limits per model are in `~/.partyline/limits.json` (`loop_limits.go`,
  `loop_failover.go`).
- **The watcher** (`ptln _watcher`, `watcher*.go`): one detached process per machine that keeps
  loop indicators current, polls `gh pr checks` for recorded PRs, restarts deciders and paused
  work, and wakes idle chat members when no chat view is open. It exits with the tmux server.

## What generates what

`internal/clispec` is the command registry. `internal/surfacescan` extracts the CLI, env and docs
surface from the tree; `internal/surfacegen` turns that into `docs/reference/*.md` and
`web/public/llms*.txt`, and `make surface-check` fails on a hand edit. `internal/docsaudit` makes
every claim in a docs page name something that exists. `web/` is the documentation site only.

## What is gone, and where

The server, web control plane, crank pipeline, daemon, parties, the Go session-sharing relay and
context threads were removed in phase 5 of `docs/plans/partyline-reduced-to-context.md`. The last commit carrying them is
tagged `pre-teardown-v0.106.0`.
