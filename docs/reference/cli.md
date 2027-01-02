---
title: CLI reference
description: Every ptln command, its flags, and its subcommands.
generated: true
covers: [cli:llms, cli:new, cli:tmux, cli:wt, cli:keepgoing, cli:private-words, cli:boundary, cli:cluster, cli:jobs, cli:connect, cli:upload, cli:memory, cli:chat, cli:remote, cli:relay, cli:state, cli:usage, cli:web, cli:search, cli:ps, cli:show, cli:tray, cli:theme, cli:upgrade, cli:version, cli:welcome, cli:man, cli:help, cli:loop]
---

<!-- GENERATED — DO NOT EDIT.
<!--
<!-- Source: internal/surface (vocabularies), internal/clispec (commands),
<!--         internal/surfacescan (routes, schema, environment).
<!-- Regenerate: make surface-gen     Verify: make surface-check
<!--
<!-- Hand edits are reverted by the next regeneration and fail CI in the meantime.
<!-- To change what this says, change the declaration it is generated from.
-->

Generated from `internal/clispec/registry.go`, which is the same declaration `ptln <command> --help` renders — so this page and the CLI cannot disagree.

| Command | What it does |
|---|---|
| [`llms`](#llms) | the session manager: every AI session on this machine in one list |
| [`new`](#new) | start a new session |
| [`tmux`](#tmux) | the tmux server that hosts sessions (needs tmux 3.3+) |
| [`wt`](#wt) | the git worktrees sessions were started in |
| [`keepgoing`](#keepgoing) | the keep-going hook on Claude sessions |
| [`private-words`](#private-words) | names that must never be committed: people, clients, machines, home paths, LAN addresses |
| [`boundary`](#boundary) | data boundaries: named folders with optional engine, model and MCP restrictions |
| [`cluster`](#cluster) | manage coordinator membership and supervised workers |
| [`jobs`](#jobs) | manage locally approved jobs and inspect their runs |
| [`connect`](#connect) | connect over SSH and upload dropped local files before pasting their host paths |
| [`upload`](#upload) | copy local files to temporary agent-readable storage on an SSH host |
| [`memory`](#memory) | facts about a repository, kept as files in memory/ |
| [`chat`](#chat) | one room where you and your running sessions talk, and they talk to each other |
| [`remote`](#remote) | pair phones for encrypted session and chat access |
| [`relay`](#relay) | host your relay or deploy it to Cloudflare, and connect computers |
| [`state`](#state) | a JSON snapshot for the tray: every open session and its state, how many are waiting on you, loops, allowances, boundaries, phone, the web page, the provider rate limit |
| [`usage`](#usage) | tokens used per day, model, session, project and kind of use, read from the engines' history |
| [`web`](#web) | the web page: usage, the Loops board and data boundaries in your browser, served from this machine while Partyline runs |
| [`search`](#search) | where a subject was discussed: full-text search across the conversations Claude, Codex and opencode saved |
| [`ps`](#ps) | the processes and containers each session started, with their ports, and what closed sessions left running |
| [`show`](#show) | the guide to cards, the small sealed web pages an agent shows through the show and ask tools |
| [`tray`](#tray) | the macOS menu-bar icon |
| [`theme`](#theme) | pick the colour palette and dark or light background |
| [`upgrade`](#upgrade) | update partyline the way it was installed (Homebrew or the install script) |
| [`version`](#version) | print the version, and whether a newer one exists |
| [`welcome`](#welcome) | the first-run screen |
| [`man`](#man) | the manual |
| [`help`](#help) | this command list |
| [`loop`](#loop) | build work in rounds that your checks and other models review; start with `ptln loop guide` |

## llms

the session manager: every AI session on this machine in one list

```
ptln                        open the session manager (same as `ptln llms`)
ptln llms <id>...           open those sessions in one terminal
ptln llms --resume          reopen the sessions you had open last time
ptln llms ls [--all]        list sessions, newest first (--all includes agent sessions)
ptln llms resume <id>       resume one session in this terminal, without the multiplexer
ptln llms model <id> [<model> | --clear]   show, set or remove the model a session is reopened on
ptln llms prune [--apply]   list sessions from removed worktrees or temporary directories (--apply moves eligible records to trash)
ptln llms --roots           where sessions are read from
ptln llms --look-in <dir>   also read sessions under another home directory
```

## new

start a new session

```
ptln new <claude|codex|gemini|opencode|goose|antigravity> [dir] [flags]
  [dir] defaults to the current directory; nothing after it is passed to the engine
  (--model is translated to the engine's own model flag, it is not passed through)
```

| Flag | |
|---|---|
| `--model <id>` | start the engine on that model, and again when the session is restored (not goose; not opencode 2, which takes its model from the project's opencode.json) |
| `--worktree <name>` | start it in a new git worktree on a branch of that name |
| `--with-state` | with --worktree, copy the uncommitted changes and untracked files into the new worktree |
| `--deps` | with --worktree, bring the dependency and build folders git ignores in this checkout (node_modules, .venv, target and the like) as copy-on-write clones; the default where the file system can clone, and nothing where it cannot |
| `--no-deps` | with --worktree, leave those folders out |
| `--keep-going N` | answer "continue?" up to N times (Claude only) |
| `--goal <text>` | the instruction given with each --keep-going continuation |

## tmux

the tmux server that hosts sessions (needs tmux 3.3+)

```
ptln tmux --resume       reopen the saved set of sessions
ptln tmux --quit         save the set, then stop every session and the server
ptln tmux --print-conf   print the generated tmux configuration
```

| Flag | |
|---|---|
| `--resume` | reopen the saved set of sessions (same as `ptln --resume`) |
| `--quit` | save the set, stop every session and the server (also ctrl-\ Q); `ptln --resume` reopens them |
| `--print-conf` | print the generated tmux configuration and exit |

## wt

the git worktrees sessions were started in

Also: `worktree`

```
ptln wt
```

| Subcommand | |
|---|---|
| `ls` | list them |
| `rm` | remove one by branch or path |
| `prune` | list finished worktrees: merged, clean and idle for a day (--yes removes them) |

## keepgoing

the keep-going hook on Claude sessions

```
ptln keepgoing
```

| Subcommand | |
|---|---|
| `status` | list sessions with keep-going armed (the default) |
| `off` | disarm keep-going on every session |

## private-words

names that must never be committed: people, clients, machines, home paths, LAN addresses

```
ptln private-words suggest [--explain] [--write] [--repo] [--dirs a,b] [--offline]
                            candidates found on this machine; --write adds them to your list
ptln private-words add <word>... [--repo]      list a word or phrase (re:<expr> for a Go regular expression)
ptln private-words ignore <word>... [--repo]   take a word off the lists and never suggest it again
ptln private-words ls                          the lists, masked
ptln private-words check --staged | --range <base> | --tree [dir] | --text <file|->
                            exit 1 if a listed word is in what is checked; findings are masked
ptln private-words hook install [--bin <path>] | hook uninstall
                            pre-commit and commit-msg hooks in this repository; existing hooks are chained
ptln private-words ci                          print a GitHub Actions job that checks pull requests

  Your list is ~/.partyline/private-words and applies to every repository; a repository may add
  <git common dir>/info/private-words. Neither is in a working tree, so neither is committed.
  A plain line matches case-insensitively as a whole word (not inside a longer word of letters
  or digits). check --staged and --range read only ADDED lines and added file names. Without any
  list, check exits 2 rather than report clean; with --hook it notes that and exits 0.
  A line containing private-words:allow is not checked.
  check --tree skips the paths in a tracked .private-words-skip (one glob per line, # comments).
  suggest reads your git identity, home folder, host names, LAN addresses, ~/.ssh/config hosts,
  GitHub accounts and organisations (gh), and the folder NAMES in your code folders (the
  parents of repositories partyline has seen, else ~/dev, ~/code, ~/src, ~/projects; set them
  with --dirs or ~/.partyline/private-words.dirs). It never opens a project's files.
  The pre-commit hook says, at most once a day, when suggest would find something new.
```

| Flag | |
|---|---|
| `--write` | suggest: add the new candidates to the list |
| `--explain` | suggest: say why each candidate was suggested |
| `--repo` | suggest, add, ignore: use this repository's list instead of yours |
| `--dirs a,b` | suggest: the folders whose sub-folder names are project and client names |
| `--offline` | suggest: skip GitHub |
| `--list <file>` | check: read this list too (CI writes a secret to a temporary file) |
| `--hook` | check: as the git hooks run it; a missing list is not an error |

## boundary

data boundaries: named folders with optional engine, model and MCP restrictions

```
ptln boundary add <dir> [--engines any|a,b] [--models any|p,q] [--default-model <id>] [--mcp any|a,b|none] [--name <text>]
  New boundaries allow any boundary-capable engine and any model; no default model means
  the engine's own default. MCP defaults to Partyline's own server only. --mcp any means
  not limited and claims no servers; other boundaries' claimed servers and aliases are withheld.
  any is case-insensitive. Use list:any,foo for literal model or MCP names, including any.
  Existing empty lists stay blocked; show prints the edit command that repairs an empty rule.
ptln boundary add <dir> --to <name>      add a folder to the boundary of that name
ptln boundary new <name> [--engines any|a,b] [--models any|p,q] [--default-model <id>] [--mcp any|a,b|none]
                            a boundary with no folder yet
ptln boundary edit <dir> [the same flags, and --mcp-add a,b --mcp-rm a,b; only those
                            given change]
ptln boundary edit --boundary <name> [the same flags]
ptln boundary ls            list the boundaries (the default)
ptln boundary rm <dir>      take the folder <dir> is in out of its boundary; its last
                            folder takes the boundary with it
ptln boundary rm --boundary <name>   remove a boundary and every folder in it
ptln boundary check [dir]   say which boundary applies to a directory, and why
ptln boundary ls --json     every boundary with its status and sessions, as JSON
ptln boundary show <name> [--json]   one boundary: its status (ok, needs restart, blocked),
                            its rules and folders, its sessions with engine, model, state and
                            whether each runs under its rules now or needs a restart to apply
ptln boundary move <session> --to <name> [--dry-run] [--yes|-y] [--plan <id>] [--json]
                            put the session's folder in the boundary: its sessions restart on
                            the same conversation and model, or close where the boundary does
                            not allow them; sessions elsewhere restart so they cannot read it
ptln boundary restart <name> [--dry-run] [--yes|-y] [--plan <id>] [--json]   restart to apply:
                            the sessions in it started under other rules or before rules were
                            recorded, and those elsewhere that can still read its folders
ptln boundary close <session> [--dry-run] [--yes|-y] [--plan <id>] [--json]   close a session's tab
  move, restart and close print what will restart, close or be left (and why, and on which
  model) before they do anything, and act only with --yes (-y) or a y at the prompt;
  --dry-run prints and stops. Each plan has an id: --plan <id> does it only while it is still
  that plan. A session is named by its pane id (%12), its key, its conversation id, its tab
  (11, or 11.2 in a split) or its title; a tab number or a title can name another session
  once windows are renumbered, so scripts use the pane id and --plan. A session whose model
  is not known starts on the boundary's default model when it joins, and is closed when the
  boundary has a restricted model list and none; one whose conversation id is not known is left running. A boundary is
  ok, needs restart, unknown (a session in it started before rules were recorded: restart
  to check) or blocked. The ctrl-\ menu's Boundaries screen (D) does the same through the
  same code.
  A boundary is a name and one set of rules holding zero or more folders. A folder is a
  repository: its worktrees, wherever they are, what is nested in them, and the temporary
  copies partyline makes of it are inside. A folder's sessions are still kept from the
  files of the boundary's other folders. What it allows is kept in
  ~/.partyline/boundaries.json (a file written by an older version, one folder per
  entry, is read as boundaries of one folder and rewritten on the next change). The
  ctrl-\ menu lists sessions under their boundary and declares through these commands.
  `add` (and `add --to`) also writes the folder's id into the repository's
  git directory (.git/partyline-boundary: never tracked, removed only by `rm`), so a
  repository that is moved, or whose boundaries file is deleted or emptied, is still in
  its boundary. A directory that is not a repository gets no marker and rests on the file
  alone. `add` with no flags allows any capable engine and any model.
  Engine/model any modes use legacy list projections in boundaries.json and
  ~/.partyline/boundaries.modes.json, bound to the declaration's exact write.
  An older Partyline sees the capable engines and model pattern * with no default,
  so unnamed-model launches are refused. Copying only boundaries.json has the same
  conservative result; reselect any modes after restoring a copy.
  MCP any, zero folders or several folders requires the newer declaration format;
  the command warns that older Partyline versions refuse launches until upgraded.
  In a boundary partyline starts only the engines and models listed, by every route:
  `ptln new`, a restored or resumed session, a relaunch. A session that names no model
  starts on the default model (opencode differs: see below). Loops and jobs are not
  available in a boundary yet.
  In a boundary partyline's own features that send the repository's text to a model or
  to another session are off: memory (capture, the overview, the setup offer, the
  per-prompt refresh, the map in AGENTS.md), chat (a session there cannot be added to the
  room, send to it or be handed its messages), the outside dispute service, and Slack
  delivery of a job's result. Nothing of a session there goes to a phone: it cannot be
  turned on for one, and a session, loop or job turned on before the boundary was
  declared is refused on every read from then on. `add` removes what is queued for the
  phone and not yet sent. What such a session posted to the chat room, before the
  boundary too, is withheld from the phone and from other sessions; you still see it.
  An interactive opencode session is never given a model there: opencode starts on the
  "model" its project's opencode.json names, so that file must name an allowed one, and
  a refusal says what to put in it (partyline does not write it). Every other model named
  in any configuration file opencode may read (the folders above, the global folder,
  agents, modes, small_model, agent files) must be allowed too, and a file that defines
  the provider of an allowed model, or cannot be read as JSON, refuses. `opencode --share` is
  refused. In the ctrl-\ menu a session in a boundary shows a lock and the boundary's
  label. A session its engine records on a model outside the list reads OUTSIDE ITS
  BOUNDARY there and is reported once; partyline does not stop it. `check` lists what is
  off in the boundary and each session running in it with its model, or "not known".
  Starting a session in a folder that contains a boundary warns once a day for that
  folder: the session is not in the boundary. `check` on such a folder says so too.
  A launch is refused wherever it cannot be said to be outside every boundary: the file
  cannot be read, a repository carries a marker the file does not know, git cannot be
  asked. Only the model's id is checked, not where it is served from; hooks and loop check
  commands are your own and are not inspected. `check` says the same.
  There is no override flag: to do what a boundary refuses, edit or remove the boundary.
  From outside: while a boundary exists, a claude or codex session partyline starts
  anywhere else cannot read the boundary's files, its worktrees or partyline's copies of
  it. Claude gets deny rules and its own sandbox (so such sessions run with the sandbox
  on), in the permission modes default and bypassPermissions; a session that would start
  in another mode is not started. Codex sessions started while a boundary exists run under
  Partyline's permission profile instead of your sandbox setting: a command with a sandbox
  flag, a profile or --add-dir of its own is not started, `ptln chat` does not work from
  inside such a session, and codex jobs are refused while a boundary exists. Neither
  engine is started outside a boundary on Linux, where this was not measured. Other
  engines are not blocked, and say so once when they start.
  MCP servers: a session in a boundary gets only the MCP servers the boundary allows
  (--mcp, by the name the engine's configuration gives each) and Partyline's own
  (partyline), which is always allowed. A new boundary allows none; `add` lists the
  servers its sessions had and says how to allow them. A boundary declared before this
  allows none too, which `ls`, `check` and a session started in it say once. A server a
  boundary lists is claimed: a session outside every boundary that lists it does not get
  it, nor a copy of it under another name (the same program and arguments, or the same
  address). Claude is started with --strict-mcp-config and a --mcp-config file holding
  only those servers (written 0600 under ~/.partyline, kept from sessions outside a
  boundary, removed after the session ends); plugin servers and claude.ai connectors are
  then off too. Codex gets every other server, and in a boundary its plugins and apps,
  switched off with -c. opencode is not started while it has a server the limit takes
  away; no other engine is started in a boundary. `claude mcp add` in a boundary's
  session writes your own configuration: the server reaches boundary sessions only once
  allowed. `edit` and `add` list the running sessions to restart. A claim withholds the
  server, not its credentials: a token in ~/.claude.json or ~/.codex/config.toml stays
  readable by any session that can read that file. A Claude launch held to a limit is
  refused while a subagent names an MCP server it may not have (not verified to be
  covered by --strict-mcp-config).
  Not covered: what an MCP server does (it is its own process outside the engine's
  sandbox, and an allowed one is sent whatever the session gives it), sessions not
  started by Partyline, and sessions already running. `check` lists every engine as
  blocked or not, the MCP servers, and each running session as covered or restart needed.
Guide: https://partyline.sh/docs/boundaries
```

| Flag | |
|---|---|
| `--engines a,b` | the engines that may start in the boundary; none listed means none may |
| `--models p,q` | patterns for the full model id, provider included (acme/secure-*); * stands for any run of characters, case matters |
| `--default-model <id>` | the model a session starts on when none is named; it must match a pattern |
| `--name <text>` | the boundary's name, shown beside its folders (--label is the older spelling) |
| `--to <name>` | add: the boundary the folder joins; its rules apply, and no rule flag is taken |
| `--boundary <name>` | edit, rm: the boundary by its name rather than by a folder in it |
| `--mcp a,b|none` | the MCP servers its sessions may use, by name; none for only Partyline's own, which is always allowed |
| `--mcp-add a,b` | edit: allow these MCP servers too |
| `--mcp-rm a,b` | edit: stop allowing these MCP servers (Partyline's own cannot be removed) |
| `--json` | ls, show, move, restart, close: print JSON |
| `--dry-run` | move, restart, close: print what would be done, and do nothing |
| `--yes` | move, restart, close: do it without asking (-y) |
| `--plan <id>` | move, restart, close: do the plan a dry run printed, only while it is still that plan |

## cluster

manage coordinator membership and supervised workers

```
ptln cluster init                         initialize the coordinator database on this machine
ptln cluster serve [127.0.0.1:7794]       run the coordinator and its scheduler in the foreground
ptln cluster invite                       print a single-use invitation valid for ten minutes
ptln cluster pair <origin> <machine-name>  enter the invitation on standard input and print the worker fingerprint
ptln cluster approve <fingerprint>        compare the named worker fingerprint and approve its membership
ptln cluster loop approve <repo> <manifest.json>   approve exact inputs on the target worker
ptln cluster loop queue <fingerprint> <manifest.json>   reserve a new branch and dispatch the approved loop or batch
ptln cluster loop revoke <digest>          withdraw a worker approval for future starts
ptln cluster loop cancel <task-id>         cancel a coordinator reservation before assignment
ptln cluster loop reconcile <task-id> --writers-stopped   release an interrupted loop after local verification
ptln cluster accounts allow|deny           set worker-local consent for account onboarding
ptln cluster local-schedules status|enable|disable  manage approved local jobs on the Linux coordinator
ptln cluster linux-image <repository@sha256:digest>  select the pinned Linux Codex image for this profile
ptln cluster restore-receipt <task-id> <worker>  import a verified completed worker journal from stdin after rollback
ptln cluster reconcile <task-id> <delivery>  record a verified disposition on the stopped worker
ptln cluster sync-usage                   export complete usage generations without prompts or filesystem paths
ptln cluster worker [--share-usage]       poll for matching locally approved schedules in the foreground
ptln cluster pause|drain|resume|remove <fingerprint>   manage new work and membership
ptln cluster status                       print local inventory, assignments and coordinated run usage as JSON
  Use a private authenticated tunnel to the loopback listener or an authenticated HTTPS reverse proxy.
  Coordination requires a canonical origin, matching branch commit and matching job approvals on both hosts.
```

## jobs

manage locally approved jobs and inspect their runs

```
ptln jobs                       list trigger, next run, local approval/pause, last result
ptln jobs add                   prompt for name, prompt file, schedule/event, engine, capabilities, local-only mode, timezone, notify, state, description, model; write jobs.yaml and print diff
ptln jobs approve <job>         show exact definition hash and capabilities; full requires typing approve full <hash>
ptln jobs run <job>             start a manual run of an approved definition
ptln jobs stop <run>            stop a run; report known remaining processes
ptln jobs accept <run>          explicitly release the lock after an unverified stop or unknown run
ptln jobs pause|resume <job>    pause or resume scheduled runs on this machine
ptln jobs rm <job>              type remove <repo#name> to remove from jobs.yaml; print diff
ptln jobs log <job>             show run history
ptln jobs show <job-or-run>     show job description, engine/model, schedule/timezone, next 3 runs, approval, last run; or run details
ptln jobs state <job> [--path | --add <name> <file> [--append]]   inspect state or explicitly write human feedback
ptln jobs notify <run> [--yes]  re-send all Slack parts; warns of duplicates and asks for confirmation unless --yes
ptln jobs notify --test [<channel-id>]   post one test message as the Slack bot (default channel if none given)
ptln jobs done --status succeeded|failed --summary <text> [--artifact <path>]   write result.json using PTLN_JOB_TOKEN and PTLN_JOB_RESULT_DIR
ptln jobs tab                   open the Jobs overview, live runs, calendar and history
  Jobs may be selected by name or repo#name when ambiguous. No watcher is required.
  Schedule presets: hourly (minute 0), daily (07:00), weekly (Monday 07:00); or five-field cron.
  Event definitions can be saved; event dispatch is not supported yet. Coordinated schedules use ptln cluster.
  Slack briefings send each ### finding separately; oversized sections continue in messages below 3500 characters.
```

| Flag | |
|---|---|
| `--status succeeded|failed` | jobs done: required result status |
| `--summary <text>` | jobs done: required summary (up to 2000 bytes) |
| `--artifact <path>` | jobs done: repeatable worktree-relative artifact |
| `--path` | jobs state: print the current state directory |
| `--add <name> <file>` | jobs state: write a file under human/ |
| `--append` | jobs state: append with --add |
| `--yes` | jobs notify: confirm re-send, which may duplicate messages |

## connect

connect over SSH and upload dropped local files before pasting their host paths

```
ptln connect <SSH-host>
  Run on your Mac or Linux client; uses your existing SSH configuration.
  Both computers need this ptln version. Connecting opts into uploading bracketed file-path pastes, without a per-drop prompt.
  Hidden and keychain paths are refused; Ctrl-C cancels transfers.
  Works in room chat and individual session drafts; never submits the draft.
  Terminals that drop unbracketed paths: use ptln upload instead.
```

## upload

copy local files to temporary agent-readable storage on an SSH host

```
ptln upload <SSH-host> <file>...
  Run locally, not inside SSH. Prints confirmed host paths; does not send chat or input.
  20 MiB per file. Files stay outside repositories and ~/.partyline.
  Desktop uploads older than seven days are removed on the next upload.
  Requires SSH key access and this ptln version on the host; no relay changes.
```

## memory

facts about a repository, kept as files in memory/

```
ptln memory build [--apply]           set the repo up: a project overview, build/test/CI facts, open questions
ptln memory build --apply --refresh   rewrite the overview from the last commit; list facts whose files changed
ptln memory add <kind> "..."         record a fact (overview|decision|constraint|contract|gotcha|question)
ptln memory ls [--all]                list current facts (--all includes superseded ones)
ptln memory brief                     what a session is told when it starts
ptln memory edit <id> "..."          rewrite a fact
ptln memory append <id> "..."        add to a fact
ptln memory verify <id>...            mark facts as checked against the code at HEAD
ptln memory rm <id>                   delete a fact
ptln memory where                     where this repo's facts are, and how many
ptln memory map                       rewrite the generated block in AGENTS.md, CLAUDE.md and GEMINI.md
ptln memory hooks [--install]         which engines refresh facts during a session, and which need a trust grant
ptln memory harvest [-n]              record facts declared in commit trailers (-n: show only)
ptln memory propose --from <src> <kind> "..."   record a fact taken from another system, with its source

  Facts are files in <repo>/memory/. partyline does not commit them; you commit them with your change.
  A fact about a machine, a ticket's status or this session alone is refused, with the reason.
```

| Flag | |
|---|---|
| `--tags a,b` | subjects; `architecture` places a fact under Architecture in the generated block |
| `--supersedes <id>` | the fact this one replaces; the old one is no longer briefed |
| `--since <rev>` | harvest this git range instead of the commits since the last harvest |
| `--repo <name>` | legacy side-repo projects: the member repo a fact is about |
| `--all` | include superseded facts |

## chat

one room where you and your running sessions talk, and they talk to each other

```
ptln chat                     open the room; plain text goes to everyone, @11 or @codex to one session
  a bare @ is literal text; @all explicitly addresses everyone
ptln chat dock                open a temporary chat sidebar in this Partyline window
  ctrl-o docks from the popup; click an @ suggestion to insert it without sending.
  in the room: /add <tab>... · /remove <tab> · /who · /stop [tab] · /go [tab] · /clear · /limit <n|off> · /help (every key) · ctrl-c leave
ptln chat add <tab>...        add sessions from outside the room
ptln chat remove <tab>...     take sessions out
ptln chat who                 who is in the room, and whether each one is listening
ptln chat send "..."          post as this session (sessions run this to reply)
ptln chat read                print the messages waiting for this session
ptln chat history             recall 20 recent messages without consuming unread messages
  --limit 1-100 · --before N · --after N · --around N · --sender you|claude|#11
  --search text · --since date · --until date · --json; dates are UTC YYYY-MM-DD or RFC3339.
  Stable message numbers; bounded excerpts; common secret shapes redacted (best effort).
ptln chat listen              wait for a message, print it, exit (Claude sessions run this in the background)
```

## remote

pair phones for encrypted session and chat access

```
ptln remote pair
ptln remote phones
ptln remote relay status
ptln remote revoke <id>
ptln remote access [ls | on <session|chat|loops|jobs> | off <session|chat|loops|jobs>]
ptln remote exclude <session>
  Phone access is off until chosen, including after upgrade. Stable ids: engine:<session-id>.
  ctrl-\ then shift-P on a session row turns it on or off; a row that is on shows ☎.
  remote_included in ~/.partyline/settings.json; chat, loops and jobs have separate switches.
  Host shell creation needs access on terminal:new (shell_open) or phone:new (term_open).
  Including a shell shares its retained screen and history as well as input.
  A screen is shared only from the exact pane recorded for an included session, shell or contractor.
  Included sessions keep watcher activity; a tool summary is sent only for its own conversation.
  An upload naming a pane follows that pane; older clients name none and need an included session open.
  ls changes nothing and prints state, kind, title, folder, tab and pane, then the id.
  A local shell is turned on by its pane, terminal:%<n>, and then keeps a stable id.
  A shell on the phone can reach everything this account can; every paired phone can use it.
  on and off refuse to run inside a pane the phone can use.
  Refusals sent to the phone name the rule only; details are in ~/.partyline/remote/session.log.
  The mailbox collects only for sessions that are on. Turning one off ends its open streams at once
  and stops everything not yet sealed for sending; what was already sealed still arrives.
  An engine started by hand in a shell can be identified on Linux only; elsewhere start it with Partyline.
ptln remote alerts
ptln remote alerts on <kind>...
ptln remote alerts off <kind>...
  Kinds: question, loop, mention, job (on unless turned off) and turn (off unless turned on).

Phone clients: native iOS/Android app, or the browser app at your relay URL.
  Native iOS is a TestFlight beta; pair each computer separately.
  Native tabs: Sessions, Loops, Jobs, Chat and Computers. Agents open as conversations.
  Reconnect never replays input; an unknown retry can execute twice.
  Native Attach: 20 MiB/file, 200 MiB/phone cache; Send during upload queues the draft.
  macOS files: ~/Library/Caches/sh.partyline/uploads/<phone>/ (private, non-executable).
  Linux files: $XDG_CACHE_HOME/partyline/uploads/<phone>/ or ~/.cache/partyline/uploads/<phone>/.
  Resize shared session is a shell control and narrows the computer's single-pane window too.
  A lost resize renewal expires after 30 seconds; old output keeps its wrapping.
  Connection errors: ~/.partyline/remote/session.log (latest 200 lines).
Guide: https://partyline.sh/docs/mobile-remote
Phone access per session: https://partyline.sh/docs/phone-access
```

| Subcommand | |
|---|---|
| `relay status` | show relay status, per-phone mailbox backlog, last upload error, last push HTTP status or transport error, and daily alert attempts (alias of ptln relay status) |
| `access` | list phone access (ls), or turn a session, chat, loops or jobs on/off; off by default |
| `exclude` | alias of remote access off |
| `include` | clear an entry of the old exclusion list only; phone access is turned on with remote access on |
| `excluded` | alias of remote access ls |
| `alerts` | list which kinds of event send a push alert, or turn kinds on or off; messages from conversations that are on are delivered either way |
| `pair` | show a private one-minute QR, compare the four-digit phone code, then press Enter on the computer |
| `phones` | list paired phones, fingerprints, paired time, and last seen |
| `revoke` | remove a phone locally and revoke its relay token; report and retry if the relay is unreachable |

## relay

host your relay or deploy it to Cloudflare, and connect computers

```
ptln relay
ptln relay setup
ptln relay discover
ptln relay approve
ptln relay service start|stop|restart|status
ptln relay deploy
ptln relay serve [--init --origin https://host] [--relay-only] [--data <dir>] [--listen <address>] [--tls-cert <file> --tls-key <file> | --acme] [--trusted-proxy <cidrs|none>]
ptln relay invite
ptln relay join <string>
ptln relay status
ptln relay forget-token
```

| Subcommand | |
|---|---|
| `(none)` | guided setup when unconfigured, otherwise relay status and settings |
| `setup` | choose hosting, discover a private gateway, compare a code, and review service installation |
| `discover` | list unverified nearby private gateways; an invite works when multicast is blocked |
| `approve` | compare one join code and approve or decline on the private gateway |
| `service` | install/start, stop/remove, restart, or inspect the private gateway user service |
| `deploy` | deploy or update the embedded Worker on your Cloudflare account's workers.dev |
| `serve` | run the embedded Go relay; --init creates a private registry without replacing existing settings; --relay-only keeps the current client connection; HTTPS required externally |
| `invite` | print a one-use invite valid for 10 minutes (Go gateway: owner machine only) |
| `join` | redeem an invite for this machine |
| `status` | show URL, RP ID, connection, phone app version, per-phone mailbox backlog, last upload error, collection errors, last push HTTP status or transport error, and daily alert attempts |
| `forget-token` | delete the saved Cloudflare token |

## state

a JSON snapshot for the tray: every open session and its state, how many are waiting on you, loops, allowances, boundaries, phone, the web page, the provider rate limit

```
ptln state
```

## usage

tokens used per day, model, session, project and kind of use, read from the engines' history

```
ptln usage                         today, the last 7 days by day, and the top five models
ptln usage --by model|session|project|kind|engine|account|day   the same range grouped another way
ptln usage --engine codex --kind job   only the rows that match (also --account, --model, --project)
ptln usage --web [--no-open] [--board]   the usage page in the browser, on the web page Partyline serves (ptln web)
ptln usage --since 30d             a longer range, in local days
ptln usage --json                  the same rows as JSON
```

| Flag | |
|---|---|
| `--since <n>d` | how many local days to cover, today included (default 7d) |
| `--by day|model|session|project|kind|engine|account` | what a row is; project is the repository, counting its worktrees; kind is who the tokens were for: you in a session, a subagent, a loop's builder, reviewer, arbiter or decider, or a job |
| `--account <home>` | only this account home, as --by account names it |
| `--engine <name>` | only this engine |
| `--model <id>` | only this model |
| `--project <path>` | only this project, as --by project names it |
| `--kind <kind>` | only this kind of use, as --by kind names it |
| `--json` | print the report as JSON |
| `--web` | open the usage page in the browser with a one-time sign-in link, as ptln web does, and print the link |
| `--no-open` | with --web: print the link and open nothing |
| `--board` | with --web: open the page on the Loops board, where backlog items are put in order, instead of on usage |

## web

the web page: usage, the Loops board and data boundaries in your browser, served from this machine while Partyline runs

```
ptln web                           open the page in the browser with a fresh one-time sign-in link
ptln web --print                   print the link instead of opening it (--no-open is the same)
ptln web --board                   land on the Loops board
ptln web --port N                  serve the page on port N from now on (kept as web_port), then open it
ptln web status                    the address, whether it is running, and who serves it
ptln web logout                    sign every browser out
  The background watcher serves the page on 127.0.0.1 only, on a port chosen once (default 57856)
  and kept as web_port in ~/.partyline/settings.json. A port another program holds is not
  passed over: nothing is served until you choose another with --port. When Partyline is not
  running, ptln web serves the page in the foreground until ctrl-c or 15 minutes unused.
  A link works once, within 3 minutes; the browser then stays signed in for 30 days from the
  sign-in, across restarts, and is signed out after 7 days without use.
  On the Loops board each loop that needs you shows the approval popup's screen with a button per
  choice; a choice asks for a fresh four-digit code, valid 2 minutes and once, and wrong codes
  count toward the popup's lockout. Only a browser signed in with a link made outside an engine
  session (ctrl-\ W) can decide there; a link an agent made with --print signs in to view only.
  Rejecting with a note stays in the popup.
```

| Subcommand | |
|---|---|
| `status` | the address, running or not, who serves it, and whether another program holds its port |
| `logout` | replace this machine's web secret (~/.partyline/web-secret): every browser is signed out and unused sign-in links stop working |

| Flag | |
|---|---|
| `--print` | print the sign-in link and open nothing |
| `--no-open` | the same as --print |
| `--board` | land on the Loops board, where backlog items are put in order, instead of on usage |
| `--port N` | keep N as web_port and serve the page there; refused when another program holds N |

## search

where a subject was discussed: full-text search across the conversations Claude, Codex and opencode saved

```
ptln search <words>                the sessions whose conversation has every word, best match first
ptln search '"deploy key"' vault   a quoted phrase, and a word
ptln search <words> --engine codex --project <path> --since 30d   only the sessions that match
ptln search <words> --json          the same results as JSON
ptln search --reindex              remove the index's files and read every conversation again, to the end
```

| Flag | |
|---|---|
| `--engine claude|codex|opencode` | only this engine's sessions |
| `--project <path>` | only sessions whose folder is this one or below it |
| `--since <when>` | only messages from then on: 7d, 12h, a local day (2026-03-01) or an RFC 3339 time |
| `--until <when>` | only messages before then; a day means through the end of it |
| `--limit <n>` | how many sessions to show (default 10, at most 200) |
| `--json` | print the report as JSON: query, results, index |
| `--reindex` | remove the index's files in ~/.partyline/search and read every conversation again, to the end and in two-second slices, so `ptln boundary add` is not held up; prints how much is indexed |

## ps

the processes and containers each session started, with their ports, and what closed sessions left running

```
ptln ps                            each open session and the processes it started: SESSION, PID, COMMAND, PORT, UP, MEM
ptln ps --left                     what closed sessions left running, then the first 10 started before tracking
ptln ps --left --all               every process started before tracking
ptln ps --json                     the same as JSON (also with --left)
ptln ps stop <session|pid|container> [--yes]   stop what a session started, or one process or container
ptln ps stop --left [--yes]        stop everything closed sessions left running
  A process is on a session's list when it was seen under the session's pane (marked det once it
  left the pane's tree), or matched by folder: an orphan in the session's folder that started while
  only that session was open there. The background watcher looks every 60 seconds (the Process scan
  interval setting, 10 to 600) and keeps the lists in ~/.partyline/processes. Nothing is stopped.
  Containers are listed too (⧉, name, image, ports, age): those a session ran with docker run or
  docker create carry the label sh.partyline.session, set by the docker wrapper first on every
  session's PATH (~/.partyline/bin); compose containers are matched by folder and time.
  ps stop lists exactly what will stop and asks y/N. A process gets SIGTERM, then SIGKILL after
  10 s if the same process (pid and start time) is still there; a container gets docker stop by
  its ID. Folder and compose matches stop only when named by pid or container. Refused from a
  pane the phone can use. Closing a session with x on Sessions stops what it started too.
```

| Subcommand | |
|---|---|
| `stop` | stop a session's processes and containers, one process or container, or (--left) all that closed sessions left running; asks y/N unless --yes |

| Flag | |
|---|---|
| `--left` | what closed sessions left running, then what was started before tracking (only this user's processes); with stop: stop what closed sessions left running, folder and compose matches excepted |
| `--all` | with --left: every process started before tracking, not the first 10 |
| `--json` | print sessions (or left and before) as JSON, with each process's pid, start time, ports and how it was matched, and each container's ID |
| `--yes` | with stop: stop without asking |

## show

the guide to cards, the small sealed web pages an agent shows through the show and ask tools

```
ptln show guide   print the authoring guide: when to use a card, an image or the running app, the markers, three examples
```

| Subcommand | |
|---|---|
| `guide` | print the authoring guide for cards |

## tray

the macOS menu-bar icon

```
ptln tray
```

| Subcommand | |
|---|---|
| `on` | run it now and at login |
| `off` | stop it and remove the login item |

## theme

pick the colour palette and dark or light background

```
ptln theme [Partyline|Blue|Mono|Paperwhite] [--background auto|dark|light] [--motion on|off] [--glyphs auto|ascii]
  --still is shorthand for --motion off; preferences apply to Partyline views.
  PARTYLINE_STILL=1 disables animation for the process; NO_COLOR selects ASCII signals.
```

## upgrade

update partyline the way it was installed (Homebrew or the install script)

Also: `update`

```
ptln upgrade
```

## version

print the version, and whether a newer one exists

Also: `--version`

```
ptln version
```

## welcome

the first-run screen

```
ptln welcome
```

## man

the manual

```
ptln man
ptln man install   install the manual in a writable man directory
ptln man --raw     print the roff source
```

## help

this command list

Also: `-h`, `--help`

```
ptln help
```

## loop

build work in rounds that your checks and other models review; start with `ptln loop guide`

```
ptln loop guide   workflow for the calling session’s engine
ptln loop review [--by claude,codex[:model]] [--base <ref>] [--brief <file>] [--report <file>]
ptln loop start --brief <file> --checks "<cmd>" [--checks ...] [--review claude,codex] [--config <file>]   (run by the session)
ctrl-\ then a                 the approval popup: with Decisions "ask me" (ctrl-\ ,), approve and decide disputes
ptln loop ready <id> --report <file>   the session says it is done; partyline checks and reviews
ptln loop dispute <id> <finding> --reason "..."
ptln loop pr <id> <url-or-number>   the session records the PR it opened at pr_ready; the board shows it and its CI
ptln loop resume <id>           run a paused review again (a reviewer could not run; a limit resumes by itself)
ptln loop delete <id>           stop a loop, or its whole batch, and remove it for good (d on its card in ctrl-\ l)
ptln loop brief <id> --file <file>
ptln loop listen <id> · wait for results (Claude background task)
ptln loop inbox <id> · read results when woken
ptln loop status [<id>]
ptln loop tab [--contractor <id>]   Loops full-screen; select a contractor; popup with ctrl-\ l
ptln loop batch start --brief <file> --brief <file> [...] --checks "<cmd>" [--config <file>]   one approval for every step (run by the session)
ptln loop batch revise <id> --brief <file> ... [--dispute <finding>=<reason>] · next <id> · status <id>
ptln loop backlog ls [--repo <dir>] [--json]   what waits to be started, in the order it will run (the Backlog column in ctrl-\ l)
ptln loop backlog add --title <text> [--idea <text> | --brief <file> [--brief <file> ...] [--checks "<cmd>" ...] [--config <file>]] [--repo <dir>]
ptln loop backlog edit <id> [--title <text>] [--idea <text> | --brief <file>] [--checks "<cmd>" ...] [--config <file>] · rm <id>
ptln loop backlog start <id>   start an item as `ptln loop start` or `batch start` would (run by the session); an idea prints what brief to write
ptln loop backlog auto (on|off) [--own-session [claude|codex]] [--repo <dir>]   start a repository's next brief or batch by itself when its loop finishes; off by default. --own-session: when the session that added an item is gone, open a session for it
ptln loop backlog listen   wait until an item bound to this session is started for it (Claude background task)
  reviews the working tree against <ref> (default: where the branch left main)
  exit 0 approve · 1 a P1 (changes_required if verified, unverified if not) · 2 a reviewer failed
```
