package main

// Spec is the spec of one session window/pane, saved in the workspace.
type Spec struct {
	AccountHome string   `json:",omitempty"` // engine configuration directory for this attached account
	Label       string   // shown in the status bar (e.g. "claude · payments")
	Key         string   // stable id (the llms session id) — dedupes "open" vs "switch"
	Model       string   // model name, shown in the session picker ("" hides it)
	Argv        []string // program + args (e.g. ["claude","--resume",id]); resumeArgv
	Dir         string   // working dir ("" inherits)
	Thread      string   // Common Ground thread this session is attached to ("" = none)
	ThreadLabel string   // the thread's human title, for the status-bar context indicator
	Engine      string   // engine name for PARTYLINE_ENGINE (claude/codex/gemini/antigravity)
	MCPs        []string // catalog MCP servers wired into this session (names; ctrl-\ m)

	// LaunchModel is the model partyline started this session on (`ptln new --model`, the model
	// step of ctrl-\ n), "" when partyline chose none. Model above is only what a transcript last
	// named. Every relaunch of the spec puts the engine's model flag for it back on Argv
	// (withLaunchModel); a build that predates the field ignores it and replays Argv, which
	// already carries the flag.
	LaunchModel string `json:",omitempty"`
	// Claimed: Key was given to this pane by the codex claim, a pairing by folder and start time
	// (chat_codex_claim.go), not reported by the engine. The pane keeps its model; the pairing
	// is never a reason to record that model under the key.
	Claimed bool `json:",omitempty"`

	// Run is "loop" or "job" for an engine a loop or a job starts, and "background" for another
	// run nobody sits in (memory capture, the overview); "" for a session. It is for the boundary
	// launch check (boundary_launch.go) and is never saved.
	Run string `json:"-"`
	// Source is the repository a temporary copy in Dir was made from (a loop's snapshot, the
	// overview's export), "" for none. The boundary is asked about it first. Never saved.
	Source string `json:"-"`
	// FirstPrompt is a first message for a session being started now, for an engine that takes
	// one on its command line (session_first_prompt.go). It goes on the command of that one
	// start, never into Argv, and is never saved: no restore or relaunch sends it again.
	FirstPrompt string `json:"-"`

	// Group ties sessions that share one split window. Empty (the only value older workspace
	// files carry) means "its own window", so a file written before merging existed restores
	// exactly as it always did. The value is the Key of the group's first session.
	Group string `json:",omitempty"`
	// Layout is tmux's window_layout string, carried by the FIRST spec of a group so a resume
	// restores the pane sizes the human left, not an even split. Ignored when Group is empty.
	Layout string `json:",omitempty"`
}
