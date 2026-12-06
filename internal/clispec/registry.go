package clispec

// Commands is the registry: every command `ptln` dispatches, declared once.
//
// Scope note, stated plainly so nobody mistakes this for more than it is. Summaries, usage, and
// subcommands are complete. FLAGS are declared for new, tmux and memory, and are filled in per
// command as parsing migrates onto the spec —
// a half-declared flag list is honest and useful, whereas a guessed one would be the exact kind of
// confident-and-wrong reference this epic exists to abolish. TestEveryDispatchedCommandHasASpec
// keeps the command list itself complete; there is no equivalent guard for flags yet, and there
// will be once parsing moves here.
var Commands = []Spec{
	{Name: "_upload", Hidden: true, Summary: "receive a bounded temporary file over authenticated SSH"},
	{Name: "mcp", Hidden: true, Summary: "serve the terminal ask tool over standard input and output"},
	{Name: "_panel-engine", Hidden: true, Summary: "launch an engine with the ask tool bound to its tmux pane"},
	{Name: "_ask-popup", Hidden: true, Summary: "show a pending terminal question"},
	{Name: "_contact-sheet", Hidden: true, Summary: "render every UI state as a deterministic plain-text contact sheet", Usage: []string{"ptln _contact-sheet [-o docs/contact-sheet.txt]"}},
	// ---- sessions ----
	{
		Group: "Sessions", Name: "llms", Summary: "the session manager: every AI session on this machine in one list",
		Usage: []string{
			"ptln                        open the session manager (same as `ptln llms`)",
			"ptln llms <id>...           open those sessions in one terminal",
			"ptln llms --resume          reopen the sessions you had open last time",
			"ptln llms ls [--all]        list sessions, newest first (--all includes agent sessions)",
			"ptln llms resume <id>       resume one session in this terminal, without the multiplexer",
			"ptln llms model <id> [<model> | --clear]   show, set or remove the model a session is reopened on",
			"ptln llms prune [--apply]   list sessions from removed worktrees or temporary directories (--apply moves eligible records to trash)",
			"ptln llms --roots           where sessions are read from",
			"ptln llms --look-in <dir>   also read sessions under another home directory",
		},
		PassThrough: true,
	},
	{
		Name: "new", Summary: "start a new session",
		Usage: []string{
			"ptln new <claude|codex|gemini|opencode|goose|antigravity> [dir] [flags]",
			"  [dir] defaults to the current directory; nothing after it is passed to the engine",
			"  (--model is translated to the engine's own model flag, it is not passed through)",
		},
		Flags: []Flag{
			{Name: "model", Arg: "<id>", Doc: "start the engine on that model, and again when the session is restored (not goose)"},
			{Name: "worktree", Arg: "<name>", Doc: "start it in a new git worktree on a branch of that name"},
			{Name: "with-state", Doc: "with --worktree, copy the uncommitted changes and untracked files into the new worktree"},
			{Name: "keep-going", Arg: "N", Doc: "answer \"continue?\" up to N times (Claude only)"},
			{Name: "goal", Arg: "<text>", Doc: "the instruction given with each --keep-going continuation"},
		},
		PassThrough: true,
	},
	{
		Name: "tmux", Summary: "the tmux server that hosts sessions (needs tmux 3.3+)",
		Usage: []string{
			"ptln tmux --resume       reopen the saved set of sessions",
			"ptln tmux --quit         save the set, then stop every session and the server",
			"ptln tmux --print-conf   print the generated tmux configuration",
		},
		Flags: []Flag{
			{Name: "resume", Doc: "reopen the saved set of sessions (same as `ptln --resume`)"},
			{Name: "quit", Doc: "save the set, stop every session and the server (also ctrl-\\ Q); `ptln --resume` reopens them"},
			{Name: "print-conf", Doc: "print the generated tmux configuration and exit"},
		},
	},
	{
		Name: "wt", Aliases: []string{"worktree"}, Summary: "the git worktrees sessions were started in",
		Subs: []string{"ls: list them", "rm: remove one by branch or path", "prune: list finished worktrees: merged, clean and idle for a day (--yes removes them)"},
	},
	{
		Name: "keepgoing", Summary: "the keep-going hook on Claude sessions",
		Subs: []string{"status: list sessions with keep-going armed (the default)", "off: disarm keep-going on every session"},
	},

	{
		Name: "jobs", Summary: "manage locally approved jobs and inspect their runs",
		Usage: []string{
			"ptln jobs                       list trigger, next run, local approval/pause, last result",
			"ptln jobs add                   prompt for name, prompt file, schedule/event, engine, capabilities, local-only mode, timezone, notify, state, description, model; write jobs.yaml and print diff",
			"ptln jobs approve <job>         show exact definition hash and capabilities; full requires typing approve full <hash>",
			"ptln jobs run <job>             start a manual run of an approved definition",
			"ptln jobs stop <run>            stop a run; report known remaining processes",
			"ptln jobs accept <run>          explicitly release the lock after an unverified stop or unknown run",
			"ptln jobs pause|resume <job>    pause or resume scheduled runs on this machine",
			"ptln jobs rm <job>              type remove <repo#name> to remove from jobs.yaml; print diff",
			"ptln jobs log <job>             show run history",
			"ptln jobs show <job-or-run>     show job description, engine/model, schedule/timezone, next 3 runs, approval, last run; or run details",
			"ptln jobs state <job> [--path | --add <name> <file> [--append]]   inspect state or explicitly write human feedback",
			"ptln jobs notify <run> [--yes]  re-send all Slack parts; warns of duplicates and asks for confirmation unless --yes",
			"ptln jobs notify --test [<channel-id>]   post one test message as the Slack bot (default channel if none given)",
			"ptln jobs done --status succeeded|failed --summary <text> [--artifact <path>]   write result.json using PTLN_JOB_TOKEN and PTLN_JOB_RESULT_DIR",
			"ptln jobs tab                   open the Jobs overview, live runs, calendar and history",
			"  Jobs may be selected by name or repo#name when ambiguous. No watcher is required.",
			"  Schedule presets: hourly (minute 0), daily (07:00), weekly (Monday 07:00); or five-field cron.",
			"  Event definitions can be saved; event dispatch and coordinated mode are not supported yet.",
			"  Slack briefings send each ### finding separately; oversized sections continue in messages below 3500 characters.",
		},
		Flags: []Flag{
			{Name: "status", Arg: "succeeded|failed", Doc: "jobs done: required result status"},
			{Name: "summary", Arg: "<text>", Doc: "jobs done: required summary (up to 2000 bytes)"},
			{Name: "artifact", Arg: "<path>", Doc: "jobs done: repeatable worktree-relative artifact"},
			{Name: "path", Doc: "jobs state: print the current state directory"},
			{Name: "add", Arg: "<name> <file>", Doc: "jobs state: write a file under human/"},
			{Name: "append", Doc: "jobs state: append with --add"},
			{Name: "yes", Doc: "jobs notify: confirm re-send, which may duplicate messages"},
		},
	},

	// ---- desktop SSH ----
	{Name: "connect", Summary: "connect over SSH and upload dropped local files before pasting their host paths",
		Usage: []string{"ptln connect <SSH-host>", "  Run on your Mac or Linux client; uses your existing SSH configuration.", "  Both computers need this ptln version. Connecting opts into uploading bracketed file-path pastes, without a per-drop prompt.", "  Hidden and keychain paths are refused; Ctrl-C cancels transfers.", "  Works in room chat and individual session drafts; never submits the draft.", "  Terminals that drop unbracketed paths: use ptln upload instead."}},
	{Name: "upload", Summary: "copy local files to temporary agent-readable storage on an SSH host",
		Usage: []string{"ptln upload <SSH-host> <file>...", "  Run locally, not inside SSH. Prints confirmed host paths; does not send chat or input.", "  20 MiB per file. Files stay outside repositories and ~/.partyline.", "  Desktop uploads older than seven days are removed on the next upload.", "  Requires SSH key access and this ptln version on the host; no relay changes."}},

	// ---- repo memory ----
	{
		Group: "Repo memory", Name: "memory", Summary: "facts about a repository, kept as files in memory/",
		Usage: []string{
			"ptln memory build [--apply]           set the repo up: a project overview, build/test/CI facts, open questions",
			"ptln memory build --apply --refresh   rewrite the overview from the last commit; list facts whose files changed",
			"ptln memory add <kind> \"...\"         record a fact (overview|decision|constraint|contract|gotcha|question)",
			"ptln memory ls [--all]                list current facts (--all includes superseded ones)",
			"ptln memory brief                     what a session is told when it starts",
			"ptln memory edit <id> \"...\"          rewrite a fact",
			"ptln memory append <id> \"...\"        add to a fact",
			"ptln memory verify <id>...            mark facts as checked against the code at HEAD",
			"ptln memory rm <id>                   delete a fact",
			"ptln memory where                     where this repo's facts are, and how many",
			"ptln memory map                       rewrite the generated block in AGENTS.md, CLAUDE.md and GEMINI.md",
			"ptln memory hooks [--install]         which engines refresh facts during a session, and which need a trust grant",
			"ptln memory harvest [-n]              record facts declared in commit trailers (-n: show only)",
			"ptln memory propose --from <src> <kind> \"...\"   record a fact taken from another system, with its source",
			"",
			"  Facts are files in <repo>/memory/. partyline does not commit them; you commit them with your change.",
			"  A fact about a machine, a ticket's status or this session alone is refused, with the reason.",
		},
		Flags: []Flag{
			{Name: "tags", Arg: "a,b", Doc: "subjects; `architecture` places a fact under Architecture in the generated block"},
			{Name: "supersedes", Arg: "<id>", Doc: "the fact this one replaces; the old one is no longer briefed"},
			{Name: "since", Arg: "<rev>", Doc: "harvest this git range instead of the commits since the last harvest"},
			{Name: "repo", Arg: "<name>", Doc: "legacy side-repo projects: the member repo a fact is about"},
			{Name: "all", Doc: "include superseded facts"},
		},
	},

	// ---- chat ----
	{
		Group: "Chat", Name: "chat", Summary: "one room where you and your running sessions talk, and they talk to each other",
		Usage: []string{
			"ptln chat                     open the room; plain text goes to everyone, @11 or @codex to one session",
			"  a bare @ is literal text; @all explicitly addresses everyone",
			"ptln chat dock                open a temporary chat sidebar in this Partyline window",
			"  ctrl-o docks from the popup; click an @ suggestion to insert it without sending.",
			"  in the room: /add <tab>... · /remove <tab> · /who · /stop [tab] · /go [tab] · /clear · /limit <n|off> · /help (every key) · ctrl-c leave",
			"ptln chat add <tab>...        add sessions from outside the room",
			"ptln chat remove <tab>...     take sessions out",
			"ptln chat who                 who is in the room, and whether each one is listening",
			"ptln chat send \"...\"          post as this session (sessions run this to reply)",
			"ptln chat read                print the messages waiting for this session",
			"ptln chat history             recall 20 recent messages without consuming unread messages",
			"  --limit 1-100 · --before N · --after N · --around N · --sender you|claude|#11",
			"  --search text · --since date · --until date · --json; dates are UTC YYYY-MM-DD or RFC3339.",
			"  Stable message numbers; bounded excerpts; common secret shapes redacted (best effort).",
			"ptln chat listen              wait for a message, print it, exit (Claude sessions run this in the background)",
		},
	},

	{Group: "Mobile remote", Name: "remote", Summary: "pair phones for encrypted session and chat access",
		Usage: []string{
			"ptln remote pair",
			"ptln remote phones",
			"ptln remote relay status",
			"ptln remote revoke <id>",
			"ptln remote exclude <session>",
			"ptln remote include <session>",
			"ptln remote excluded",
			"  Sessions: chat, claude:<session-id> or codex:<session-id>; affects future mailbox queueing.",
			"",
			"Phone clients: native iOS/Android app, or the browser app at your relay URL.",
			"  Native iOS is a TestFlight beta; pair each computer separately.",
			"  Native tabs: Sessions, Loops, Jobs, Chat and Computers. Agents open as conversations.",
			"  Reconnect never replays input; an unknown retry can execute twice.",
			"  Native Attach: 20 MiB/file, 200 MiB/phone cache; Send during upload queues the draft.",
			"  macOS files: ~/Library/Caches/sh.partyline/uploads/<phone>/ (private, non-executable).",
			"  Linux files: $XDG_CACHE_HOME/partyline/uploads/<phone>/ or ~/.cache/partyline/uploads/<phone>/.",
			"  Resize shared session is a shell control and narrows the computer's single-pane window too.",
			"  A lost resize renewal expires after 30 seconds; old output keeps its wrapping.",
			"  Connection errors: ~/.partyline/remote/session.log (latest 200 lines).",
			"Guide: https://partyline.sh/docs/mobile-remote",
		},
		Subs: []string{"relay status: show relay status, per-phone mailbox backlog, last upload error, last push HTTP status or transport error, and daily alert attempts (alias of ptln relay status)", "exclude: exclude a stable session ID from future mailbox queueing", "include: allow future mailbox queueing for an excluded session", "excluded: list excluded session IDs", "pair: show a private one-minute QR, compare the four-digit phone code, then approve on the computer", "phones: list paired phones, fingerprints, paired time, and last seen", "revoke: remove a phone locally and revoke its relay token; report and retry if the relay is unreachable"}},

	{Group: "Mobile remote", Name: "relay", Summary: "host your relay or deploy it to Cloudflare, and connect computers",
		Usage: []string{"ptln relay", "ptln relay setup", "ptln relay discover", "ptln relay approve", "ptln relay service start|stop|restart|status", "ptln relay deploy", "ptln relay serve [--init --origin https://host] [--relay-only] [--data <dir>] [--listen <address>] [--tls-cert <file> --tls-key <file> | --acme] [--trusted-proxy <cidrs|none>]", "ptln relay invite", "ptln relay join <string>", "ptln relay status", "ptln relay forget-token"},
		Subs:  []string{"(none): guided setup when unconfigured, otherwise relay status and settings", "setup: choose hosting, discover a private gateway, compare a code, and review service installation", "discover: list unverified nearby private gateways; an invite works when multicast is blocked", "approve: compare one join code and approve or decline on the private gateway", "service: install/start, stop/remove, restart, or inspect the private gateway user service", "deploy: deploy or update the embedded Worker on your Cloudflare account's workers.dev", "serve: run the embedded Go relay; --init creates a private registry without replacing existing settings; --relay-only keeps the current client connection; HTTPS required externally", "invite: print a one-use invite valid for 10 minutes (Go gateway: owner machine only)", "join: redeem an invite for this machine", "status: show URL, RP ID, connection, phone app version, per-phone mailbox backlog, last upload error, collection errors, last push HTTP status or transport error, and daily alert attempts", "forget-token: delete the saved Cloudflare token"},
	},

	// ---- this machine ----
	{Group: "This machine", Name: "state", Summary: "a JSON snapshot: live sessions, how many are waiting on you, the provider rate limit"},
	{
		Name: "usage", Summary: "tokens used per day, model, session, project and kind of use, read from the engines' history",
		Usage: []string{
			"ptln usage                         today, the last 7 days by day, and the top five models",
			"ptln usage --by model|session|project|kind|engine|account|day   the same range grouped another way",
			"ptln usage --engine codex --kind job   only the rows that match (also --account, --model, --project)",
			"ptln usage --web [--no-open]       serve the usage page on this machine and open it",
			"ptln usage prices [--json]         the price table behind the API-equivalent cost, and where each entry came from",
			"ptln usage --since 30d             a longer range, in local days",
			"ptln usage --json                  the same rows as JSON",
		},
		Flags: []Flag{
			{Name: "since", Arg: "<n>d", Doc: "how many local days to cover, today included (default 7d)"},
			{Name: "by", Arg: "day|model|session|project|kind|engine|account", Doc: "what a row is; project is the repository, counting its worktrees; kind is who the tokens were for: you in a session, a subagent, a loop's builder, reviewer, arbiter or decider, or a job"},
			{Name: "account", Arg: "<home>", Doc: "only this account home, as --by account names it"},
			{Name: "engine", Arg: "<name>", Doc: "only this engine"},
			{Name: "model", Arg: "<id>", Doc: "only this model"},
			{Name: "project", Arg: "<path>", Doc: "only this project, as --by project names it"},
			{Name: "kind", Arg: "<kind>", Doc: "only this kind of use, as --by kind names it"},
			{Name: "json", Doc: "print the report as JSON"},
			{Name: "web", Doc: "serve the usage page on 127.0.0.1, print its one-time address and open it in the browser"},
			{Name: "no-open", Doc: "with --web: print the address and open nothing"},
		},
	},

	{
		Name: "tray", Summary: "the macOS menu-bar icon",
		Subs: []string{"on: run it now and at login", "off: stop it and remove the login item"},
	},
	{Name: "theme", Summary: "pick the colour palette and dark or light background",
		Usage: []string{"ptln theme [Partyline|Blue|Mono|Paperwhite] [--background auto|dark|light] [--motion on|off] [--glyphs auto|ascii]",
			"  --still is shorthand for --motion off; preferences apply to Partyline views.",
			"  PARTYLINE_STILL=1 disables animation for the process; NO_COLOR selects ASCII signals."}},
	{Name: "upgrade", Aliases: []string{"update"}, Summary: "update partyline the way it was installed (Homebrew or the install script)"},
	{Name: "version", Aliases: []string{"--version"}, Summary: "print the version, and whether a newer one exists"},
	{Name: "welcome", Summary: "the first-run screen"},
	{Name: "man", Summary: "the manual", Usage: []string{"ptln man", "ptln man install   install the manual in a writable man directory", "ptln man --raw     print the roff source"}},
	{Name: "help", Aliases: []string{"-h", "--help"}, Summary: "this command list"},

	// ---- spawned by other programs, never typed ----
	// Typed by agent sessions, and listed so they find it: a session that ran `ptln --help` and saw
	// no loop went looking for the removed `crank` instead.
	{Group: "Loops", Name: "loop", Summary: "build work in rounds that your checks and other models review; start with `ptln loop guide`",
		Usage: []string{
			"ptln loop " + LoopGuide + "   workflow for the calling session’s engine",
			"ptln loop review [--by claude,codex[:model]] [--base <ref>] [--brief <file>] [--report <file>]",
			"ptln loop " + LoopStart + " --brief <file> --checks \"<cmd>\" [--checks ...] [--review claude,codex] [--config <file>]   (run by the session)",
			"ctrl-\\ then a                 the approval popup: with Decisions \"ask me\" (ctrl-\\ ,), approve and decide disputes",
			"ptln loop " + LoopReady + " <id> --report <file>   the session says it is done; partyline checks and reviews",
			"ptln loop " + LoopDispute + " <id> <finding> --reason \"...\"",
			"ptln loop pr <id> <url-or-number>   the session records the PR it opened at pr_ready; the board shows it and its CI",
			"ptln loop resume <id>           run a paused review again (a reviewer could not run; a limit resumes by itself)",
			"ptln loop delete <id>           stop a loop, or its whole batch, and remove it for good (d on its card in ctrl-\\ l)",
			"ptln loop brief <id> --file <file>",
			"ptln loop " + LoopListen + " <id> · wait for results (Claude background task)",
			"ptln loop " + LoopInbox + " <id> · read results when woken",
			"ptln loop status [<id>]",
			"ptln loop tab [--contractor <id>]   Loops full-screen; select a contractor; popup with ctrl-\\ l",
			"ptln loop " + LoopBatch + " " + LoopStart + " --brief <file> --brief <file> [...] --checks \"<cmd>\" [--config <file>]   one approval for every step (run by the session)",
			"ptln loop batch revise <id> --brief <file> ... [--dispute <finding>=<reason>] · next <id> · status <id>",
			"  reviews the working tree against <ref> (default: where the branch left main)",
			"  exit 0 approve · 1 a P1 (changes_required if verified, unverified if not) · 2 a reviewer failed",
		}},
	{Name: "keepgoing-hook", Summary: "engine hook for --keep-going", Hidden: true},
	{Name: "limits-statusline", Summary: "capture Claude account limits and forward status-line input", Hidden: true},
	{Name: "memory-hook", Summary: "engine hook: re-brief a running session with new project memory", Hidden: true},
	{Name: "memory-capture-hook", Summary: "engine hook: record what a session learned, without being asked", Hidden: true},
	{Name: "chat-hook", Summary: "engine hook: hand waiting chat messages to a session", Hidden: true},
	{Name: "_jobs-supervise", Summary: "supervises one approved job run", Hidden: true},
	{Name: "_watcher", Summary: "background watcher: loop indicators, and chat wakes when no chat view is open", Hidden: true},
	{Name: "_contractor", Summary: "runs one contractor (an agent a loop started) inside its window", Hidden: true},
	{Name: "_update", Summary: "the popup that offers a new release: update now, skip it, or update automatically", Hidden: true},
	{Name: "_tray-refresh", Summary: "after an update: rebuild the tray app around the new tray binary and restart it", Hidden: true},
}
