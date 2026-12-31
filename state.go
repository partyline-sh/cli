package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// state.go — `ptln state`, ONE machine-readable snapshot of everything this machine is doing.
//
// The tray polls this. It's a superset of `ptln daemon state` because the tray shows more than the
// daemon: whether you're signed in, and which AI sessions are live — in particular which ones are
// WAITING ON YOU, the state that costs real wall-clock and is invisible when the terminal is buried.
//
// The tray reimplements nothing: one exec, one JSON object, all logic staying in the CLI.
//
// EMITS NO SECRETS and NO ABSOLUTE PATHS beyond the session cwd, which is the user's own directory
// shown back to them on their own machine (the no-path invariant protects the CONTROL PLANE from
// learning local paths — this never leaves the box).

// sessionState is one live AI session as the tray shows it: enough to identify and act on, never the
// conversation itself. STATE AND CONTROL, NEVER CONTENT — the O.13 line.
type sessionState struct {
	ID     string `json:"id"`
	Tool   string `json:"tool"`             // claude | codex | gemini | …
	Dir    string `json:"dir,omitempty"`    // working directory basename
	Title  string `json:"title,omitempty"`  // first user message, already trimmed
	Status string `json:"status,omitempty"` // "waiting" (your move) | "active" (working) | "idle"
	// From Partyline's tmux server (state_tray.go): the pane to switch to, the tab's title, the
	// folder, since when it is in its state, and how long it has worked. Bound: inside a data
	// boundary, so Title is withheld.
	Pane    string `json:"pane,omitempty"`
	Tab     string `json:"tab,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Since   string `json:"since,omitempty"`
	Elapsed string `json:"elapsed,omitempty"`
	Bound   bool   `json:"bound,omitempty"`
}

// rateLimitState mirrors the local breadcrumb crank leaves when a provider refuses work. Present
// only while it's still relevant — see readRateLimitNote for the staleness rules.
type rateLimitState struct {
	ResetAt string `json:"reset_at,omitempty"` // RFC3339; empty = none given (needs a human, not a wait)
	Note    string `json:"note,omitempty"`
	Run     string `json:"run,omitempty"`
}

type machineState struct {
	Version  string         `json:"version"`
	At       string         `json:"at,omitempty"` // when the watcher wrote it (state_snapshot.go)
	Sessions []sessionState `json:"sessions"`
	Waiting  int            `json:"waiting"` // sessions blocked on you — the number worth a badge
	// RateLimit is set when the model provider is currently refusing work on this machine. It's the
	// difference between "the fleet is quiet" and "the fleet is stopped", which look identical
	// otherwise — and the run that made this worth surfacing burned 2.7M tokens before anyone noticed.
	RateLimit *rateLimitState `json:"rate_limit,omitempty"`
	// The rest of what the tray shows, each read from this machine (state_tray.go).
	Update     string           `json:"update,omitempty"` // a newer release, from the update check's cache
	Loops      *stateLoops      `json:"loops,omitempty"`
	Limits     []stateLimit     `json:"limits,omitempty"`
	Boundaries *stateBoundaries `json:"boundaries,omitempty"`
	Phone      *statePhone      `json:"phone,omitempty"`
	Web        *stateWeb        `json:"web,omitempty"`
}

func currentMachineState() machineState {
	ms, _ := currentMachineStateWatched()
	return ms
}

// currentMachineStateWatched is currentMachineState and the histories the sessions it shows were
// read from, which the watcher watches for a change (state_inputs.go).
func currentMachineStateWatched() (machineState, []string) {
	ms := machineState{
		Version: version,
	}
	if n := readRateLimitNote(); n != nil {
		rl := &rateLimitState{Note: n.Note, Run: n.Run}
		if !n.ResetAt.IsZero() {
			rl.ResetAt = n.ResetAt.Format(time.RFC3339)
		}
		ms.RateLimit = rl
	}
	// Every session open in Partyline, as the ctrl-\ menu lists them. Before, only sessions whose
	// history file had been written in the last 45 seconds were listed: one waiting on you for
	// minutes, or idle, was not, so a machine with eleven sessions open showed one.
	// One scan of the engines' histories serves the statuses and the titles.
	all := stateLiveSessions()
	items := stateMenuItems(all)
	if items != nil {
		ms.Sessions = stateFromMenu(items, all)
	} else {
		for _, s := range all {
			if !s.Live {
				continue // without Partyline's tmux server, what is writing now
			}
			row := sessionState{ID: s.ID, Tool: s.Tool, Dir: baseName(s.Cwd), Folder: s.Cwd, Status: s.Status}
			// A session in a data boundary, or one whose folder cannot be placed, shows no title.
			if row.Bound = s.Cwd == "" || stateInBoundary(s.Cwd); !row.Bound {
				row.Title = clipTitle(s.Title)
			}
			ms.Sessions = append(ms.Sessions, row)
		}
	}
	for _, s := range ms.Sessions {
		if s.Status == "waiting" {
			ms.Waiting++
		}
	}
	stateExtras(&ms, items)
	return ms, stateWatchedFiles(items, all)
}

// currentPeerState assembles the peer slice from LOCAL FILES ONLY. Returns nil when there is nothing
// to report, so the key is absent rather than a row of zeroes.
//
// `ptln state` IS A LOCAL READ. THE TRAY POLLS IT EVERY 4 SECONDS FROM A BACKGROUND PROCESS.
// Nothing on this path may make a network call, now or later. Wire an API fetch in here and you have
// built a 4s poll of the control plane on every user's machine, running whether or not anyone is
// looking at the menu — and one that fails the whole snapshot when the network hiccups. The three
// sources below are all on disk and all already pruned by their owners:
//
//	pending-consults.json  the daemon's queue of questions waiting on the owner (read-only view)
//	peer-messages.json     my asks and the answers that landed while I worked
//	consult-budget.json    today's auto-answer ledger, which doubles as the observability counter
//
// If a future version genuinely needs a remote read, it belongs behind a different command that the
// tray does not poll.

// stateMain prints the snapshot as one JSON object. Always exits 0 with valid JSON when it can —
// the tray polls this, and a non-zero exit would read as "CLI missing" rather than "nothing running".
func stateMain() {
	_, _ = os.Stdout.Write(stateOutput()) // state_snapshot.go
}

// baseName reduces a session cwd to its final component — "partyline" not "/Users/you/dev/partyline".
// The tray has one narrow menu, and the basename is what actually distinguishes two live sessions.
func baseName(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

// clipTitle bounds a session title for a menu bar row. Titles are the first user message verbatim,
// and a real one in testing ran to several hundred words — enough to blow the menu off the screen.
func clipTitle(t string) string {
	const max = 70
	r := []rune(strings.TrimSpace(strings.ReplaceAll(t, "\n", " ")))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}
