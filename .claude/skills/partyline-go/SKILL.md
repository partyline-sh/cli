---
name: partyline-go
description: Go conventions and learned footguns for the partyline codebase (pty/ssh/terminal engine + CLI). Use when writing or reviewing any Go code in this repo — covers terminal-dimension safety, raw-mode hygiene, channel patterns for fan-out, wish/bubbletea/pty idioms, and test patterns for tty-less environments.
---

# partyline Go conventions

## Stack (don't add deps casually)
stdlib-first. Blessed: charmbracelet (wish/ssh/bubbletea/bubbles/lipgloss),
creack/pty, golang.org/x/{term,crypto}. Coming: tailscale.com/tsnet. Anything
else: justify in the PR/commit message.

## Terminal safety (learned via panics)
- **Clamp every dimension.** tty-less ssh clients send 0×0 WindowSize; tiny panes
  send absurdities. Floor: width ≥ 20, height ≥ 8, viewport height ≥ 3.
- **Raw mode is a loan.** Every `term.MakeRaw` gets a `defer term.Restore` in the
  same function, plus restore on signal paths. A leaked raw mode bricks the user's
  terminal — treat it like an unlocked mutex.
- pty size is ONE size: clamp to the smallest attached participant (tmux rule);
  resize-jiggle (rows−1 → rows, ~60ms apart) forces full-screen repaints.

## Concurrency patterns (the house style)
- **Fan-out never blocks the line:** per-subscriber buffered channels with
  `select { case ch <- v: default: }` drop-on-full. One slow viewer must never
  stall the pty read loop.
- One writer goroutine per connection; close the channel to end it.
- Guard shared state with one mutex per struct; release before calling anything
  that can re-enter (Notice/Append patterns in ptysess and hub).
- `atomic.Bool` for intent flags read across goroutines (e.g. Bridge.stopping).

## Input handling
- Byte-level state machines, allocations-free in the hot path. Prefix key
  (ctrl-\, 0x1C) and /p-command line tracking live in HandleInput — extend there,
  don't add parallel scanners.
- /p commands: intercept at Enter, erase with ctrl-u (0x15), swallow the Enter.
  Never let the shell see a partyline command.

## Testing (everything must run headless)
- Every interactive path needs a no-tty degrade (see shell.go: skip MakeRaw when
  `!term.IsTerminal`). This is what makes piped smoke tests possible:
  `printf 'echo X\n' | ./partyline -- bash --norc -i`.
- ssh-leg tests: hold stdin open with a fifo (`mkfifo`; `sleep N > fifo &`) —
  plain pipes EOF instantly and kill the session.
- Assert on captured bytes with `strings | grep`, not exact ANSI matches.

## Shell-out footguns
- `pkill -f PATTERN` self-matches if PATTERN appears in your own cmdline — use
  the `[b]racket` trick or kill by PID.
- macOS has no `timeout`; use background + sleep + kill, or fifo-timed stdin.

## Process lifecycle
- Reap children: `cmd.Wait()` only after stdout EOF (drain first, then reap).
- Intentional kills set a `stopping` flag first so they aren't reported as crashes.
- Everything that opens (pty, listener, raw mode, subscription) pairs with a
  visible close path — partyline's failure mode is a wedged terminal, not a leak.

## Style
- Files small; `internal/ptysess` is the only sanctioned growth point.
- Comments explain *why* (the footgun, the protocol quirk), not what.
- Errors: wrap with context at boundaries (`fmt.Errorf("…: %w", err)`); fatal only
  in main.
