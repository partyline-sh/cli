# partyline — project guide

One binary, `ptln`, that manages every AI coding session on a machine, keeps what a team has
learned about a repository IN that repository as one markdown file per fact under `memory/`, runs a
chat between sessions, and runs loops: work a session or a contractor builds in rounds that the
repository's checks and other models review. There is no server, no account, no hosted product.
`partyline.sh` serves documentation and the installer, nothing else.

The reduction from the previous product is recorded in `docs/plans/partyline-reduced-to-context.md`.
The last commit with the server, crank, web control plane and context threads intact is tagged
`pre-teardown-v0.106.0`; that tag is the only reason git history needs to be read for any of it.

## Layout

```
main.go              dispatcher — every verb is a case here, and clispec asserts the two agree
llms_*.go            the session manager (TUI, mux, delete, worktrees)
tmux_*.go            the tmux host, the ctrl-\ menu and its key bindings
memory_*.go          repo-local memory: store, gate, mutate, map, engines (hooks), build, hook
chat_*.go            the chat room: store, delivery (hooks, listener, guarded wake), screen
loop_*.go            loops: runs, rounds, checks, reviews, batches, the approval popup, settings,
                     the decider
contractor*.go       contractors: the builders, reviewers and arbiters a loop starts
watcher*.go          the background watcher: loop indicators, PR checks, chat wakes
boundary_*.go        data boundaries: ~/.partyline/boundaries.json, the marker a repository carries
                     (<git common dir>/partyline-boundary), boundaryFor (the one membership
                     answer, fail closed) and boundaryAllowsLaunch (the one launch check; every place that
                     starts an engine calls it, and TestEveryLaunchSiteAsksTheBoundary fails
                     when a launch is added without it). A boundary is a named set of folders
                     (boundary_group.go) but every check works on ONE folder carrying its rules
                     (flattenGroups): "the same boundary" is the same Group, not the same Path,
                     and a folder's sessions are still read-blocked from its siblings
tmux_menu_bound*.go  the boundary screens of the ctrl-\ menu; they act only through the
                     `ptln boundary` functions and the menu's reattach (menuBoundActs)
card*.go, show_*.go  cards: sealed web pages an agent shows through the show and ask MCP tools, kind app,
                     screenshots. localpage/card is the host page and frame bridge; cmd/ptln-show is
                     the macOS viewer. The seal is stated in card_page.go; read it before touching a policy
search_*.go          session search (`ptln search`, and `/` on All sessions): an FTS5 index of the
                     conversations claude, codex and opencode saved, in ~/.partyline/search (a cache;
                     search_index.go says what it holds). It reads through the phone transcript's
                     parsers, so tool output never reaches it. A session is inside a boundary, for
                     search, when ANY folder it worked in is (search_member.go says exactly how a
                     folder is judged); those folders are kept with the session and membership
                     answers are kept with a fingerprint, so a run or a query asks git only when
                     something changed. A new reader, or a new way to show rows, goes through
                     searchMembership / searchShown
managed_block.go     upsert-between-markers; the memory layer owns it and outlives its callers
internal/clispec     the command registry — the single source for help, man page checks, docs
internal/surfacegen  generates docs/reference/*.md and web/public/llms*.txt; hand edits fail CI
internal/surfacescan extracts the CLI and docs-page surface the audit claims against
internal/docsaudit   `make docs-audit`: every docs claim must name something that exists
internal/engine      per-engine knowledge: binaries, labels, tool postures
docs/partyline.1     the man page; tests assert it names every command and no phantom
web/                 the documentation site only (Next, static). `web/src/app/(marketing)/docs`
```

## The two rules that are not negotiable

- **partyline never commits, pushes or rewrites history in the user's repository.** A fact lands in
  the working tree for the person to commit with the change that taught it. Whether a directory is
  the user's repo or a partyline-owned clone is decided by LOCATION (`isRepoLocalMemory`), never by
  a flag a caller could forget. `memory_sync.go` is the guard; it is a protected path in CI. The one
  exception is batch-step commits: when a batch step built by a contractor passes its round,
  partyline commits exactly the reviewed tree in the batch's checkout (`loop_builder_commit.go`,
  docs/plans/partyline-loops.md "Superseded: builders are contractors"). It still never pushes or
  rewrites history, and never commits memory.
- **A fact needs evidence; a guess becomes a question.** `memory_gate.go` refuses host state,
  machine config and work-item status at write time, with the reason. `memory_build.go` records only
  what it can cite and turns everything else into an open `question`. Do not loosen either to make a
  seed look fuller.

## Hard rules

- **Every command change lands on all four surfaces in the same commit**: `internal/clispec/registry.go`
  (then `make surface-gen`, which regenerates `docs/reference/cli.md` and the llms files), the man
  page `docs/partyline.1`, the web docs under `web/src/app/(marketing)/docs`, and the command's own
  help output. They drift the moment they are done separately; the tests that catch it
  (`TestEverySpecIsDispatched`, `TestManPageNamesEveryCommand`, `make docs-audit`) exist because
  they drifted.
- **Every environment variable the code reads shows up in `docs/reference/environment.md`.** The
  page is generated from surfacescan's env facet, which extracts every `os.Getenv` in the tree, so
  there is no separate registry to keep in step any more — `make surface-check` fails if the page
  is stale. The page lists each variable and the file that reads it, nothing more — so when the
  variable is someone else's (`GEMINI_CLI_TRUST_WORKSPACE`), say whose it is and why we read it in
  a comment at the read site, because that is the only place the reason survives.
- **Trim every env value on read.** Trailing whitespace in a secret is a silent auth failure.
  Secrets live only in gitignored env files, never in git, never echoed into committed files.
- **Rendering is a test.** The last two launcher bugs (`644h54m ago`, every fact id rendering as
  the same date) were invisible to assertions and obvious on screen. Run the thing and look.
- **Deleting a test because it mentions something deleted is how coverage disappears.** Remove the
  individual test functions that exercise a dead path; keep the file and the rest.
- **The repo is `partyline-sh/partyline`. Pushes and repo creation are confirm-first**: check
  which identity acts (`gh auth status`) before any outward git operation.
- **Review-vs-ticket before every merge.** Re-read the diff against the request and ask what
  someone excellent at this would criticise. Green gates are necessary, not sufficient.

## Gates

```
make check          # go build/vet/test + surface drift, web tsc/vitest/build, relay tests
make surface-check  # generated artifacts match their generators
make docs-audit     # 0 PHANTOM — no doc claims code that does not exist
node scripts/lint-ratchet.mjs   # no NEW lint errors (1 known, in web/eslint-baseline.json)
```

## Engines and hooks

Facts reach every engine through its own memory file (`AGENTS.md` / `CLAUDE.md` / `GEMINI.md`),
written between managed markers by `memory_map.go`. That needs no hook and no trust grant and is
the floor. Hooks add mid-session refresh only. Codex disables an untrusted hook SILENTLY, so
`ptln memory hooks` reports its trust as `unknown` and never claims the hook runs; codex config is
printed to paste, never written, because there is no TOML writer here. Gemini's event mapping is
taken from its own `hooks migrate` command and is untested on this account.

## Gotchas

- **The ctrl-\ menu's command hotkeys fire from the Sessions tab too** (the default branch of
  menuModel.update matches every row's key). A new key on the Sessions list must not be a command's
  key, or it must be taken before that loop and only where it applies: `n` on a boundary's row is,
  `⇧N` stays "new AI session", so a new boundary is `⇧A`.
- **On Sessions, `d` and `s` are taken before the hotkey loop** (the new-session form,
  tmux_menu_dispatch_widget.go; a session's handed-off work, tmux_menu_accordion.go), and `→`/`←`
  open and close that work only on a row that has some. While the form is open every key goes to
  menuModel.widgetKey, as the search box does it; a window with no room for the form takes the
  task alone on the hint line. The box under the list only names the saved choice.
- **The form works on a copy of the choice** (menuDispatch.form): only Start and Save write it
  back and to ~/.partyline/dispatch.json. The folder's branch, repository and boundary are read
  in dispatchSync when the folder changes, never while painting; in a boundary's folder the
  engine and model are brought to what the boundary offers (widgetSnap), and the launch check
  still decides.
- **A task typed in the menu's form is never in a saved Spec, and for claude and codex never on
  a command line.** It is left on the new pane as the option `@ptln_dispatch` and typed by the
  watcher (dispatchDeliver, tmux_menu_dispatch_deliver.go), into an idle, empty prompt. Unlike
  wakePane it types into a watched pane, and only into the pid and start time recorded at the
  start; the option is cleared before ⏎ so nothing is typed twice. Lines typed into a pane go
  through tmuxTypeKeys: a trailing `;` must be its own `\;` word. opencode is handed the task as
  it starts instead: `Spec.FirstPrompt` (`json:"-"`) becomes the one argument `--prompt=<task>`
  of the start tmuxMergeIdentity makes (session_first_prompt.go) and of nothing else, so the
  pane's saved Spec, a relaunch and a restore do not hold it. Always the `=` form: opencode reads
  `--prompt <text>` with a text starting in `-` as its own flags.
- **Nothing in the form leaves the menu.** Model and Folder open under their fields
  (tmux_menu_dispatch_models.go, tmux_menu_dispatch_folder.go), drawn by widgetInline; no
  `tea.Exec`, no Pick/Input form (TestDispatchFormNeverLeavesTheMenu). The folder menu is read in
  a command, up to dispatchDirCap entries, folders' names only; a listing for text since changed
  is dropped by its seq. While an input is open its keys are taken before every other key of the
  form (ctrl-u clears the input, not the task).
- **The menu asks for the mouse only while a row has handed-off work** (menuModel.clickable):
  mouse capture stops the terminal's own text selection. A Spec's Argv is saved and
  replayed on every restore: a prompt put there would be sent again.
- **The menu's activity and subagent lines are read in the status scan, never while painting**
  (menuActivityStates): the end of the history only, cached by size and time. For a session in a
  boundary the scan keeps generic words only; nothing named reaches the row.
- **A pending confirm (x twice) is cleared at the top of every key press** in menuModel.update and
  restored only for the armed row's own hotkey. A new screen or key needs nothing to keep that.
- **boundaries.json is written in the older one-folder form whenever every boundary has exactly
  one folder** (boundary_shape.go), so an older ptln can still read it. The newer form is written
  only once a boundary has no folder or several; an older ptln then refuses every launch.
- **Boundary membership takes the nearest folder** (boundary_member_listed.go), never the first in
  file order; a marked repository above a listed folder does not win over it.
- **The search index matches words within one message**, not across a session: `a b` finds a
  message with both. A row is a message or one turn's tool calls; an opencode session is read
  again whole when it changes (its rows are rewritten in place), a claude or codex file from the
  offset it was read to. The All sessions screen only reads the index and gives up after
  searchMenuWait; the watcher and `ptln search` are the writers, one at a time (the lock in
  ~/.partyline/search).
- **A query and the All sessions screen never ask boundary membership** (no git): they show a
  session only when every one of its folders has a kept answer whose fingerprint still stands
  (searchShown). Only a run asks, within its budget; `ptln boundary add` asks with none. A test
  whose session folders do not exist on disk sees them left out as soon as a boundary is
  declared: a folder that is gone and tied to no repository fails closed.
- **Every path that deletes index rows marks the log to be cut** (searchDeleteRows →
  searchRemoved), and the run ends with searchCheckpoint; a cut a reader blocked is tried again
  by the next run. A new delete goes through searchDeleteRows.
- **The index keeps one named field per tool** (searchTargetFields), never "the first argument",
  and text is redacted before it is cut (search_redact.go).
- **protectedPaths ends with the search index's folder** whenever it lists anything, so a test
  that compares the whole list names it (resolveDir(searchDir())).
- **A new worktree's files are copy-on-write clones where the file system can make them**
  (internal/gitwt/clone.go: APFS, btrfs, xfs), and its index is written by partyline, not git
  (clone_index.go). A clone is only vouched for after it is hashed in the new worktree, and
  `git reset --hard` writes everything else, so the checkout is right whatever the source held.
  A plain `git worktree add` still runs where cloning cannot be trusted (clone_detect.go) or the
  file system cannot clone, which includes the checks container: tests there cover that path, and
  the clone path only runs on a Mac. Dependency folders are cloned, never copied.

## PR mechanics

- Every PR's base is `main`; never stack PR bases. Pass `--base main` explicitly.
- Never push to a branch without checking its PR state first (`gh pr view <branch> --json state`);
  commits pushed after a merge are silently orphaned.

## Conventions

- Keep files small. Move a helper to where it belongs rather than into a junk drawer.
- Commit style: what + why. The why is the part that is not in the diff.
