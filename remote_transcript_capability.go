package main

import "strconv"

// transcriptReadable reports whether this computer can read an engine's conversation. A phone is
// told per session (transcriptCapability), so it needs no list of engines of its own.
func transcriptReadable(engine string) bool {
	switch engine {
	case "claude", "codex", "opencode":
		return true
	}
	return false
}

// transcriptCapability marks a sessions row for an engine with whether its conversation can be read.
func transcriptCapability(row map[string]string) {
	if !declaredShell(row["engine"]) {
		row["transcriptReader"] = strconv.FormatBool(transcriptReadable(row["engine"]))
	}
}
