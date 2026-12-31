package main

// Including a shell authorizes its retained screen and history: the grant is on the shell
// itself. A conversation found running in a shell needs that shell's grant too, because the
// screen also holds what ran there before. Identity comes from this pane's own record only.
func remoteScreenIdentity(pane string) (string, error) {
	for _, row := range remotePaneInventory(pane) {
		if row["pane"] != pane {
			continue
		}
		if err := remoteRowAccess(row); err != nil {
			return "", remoteCaptureRefusal{err}
		}
		// The engine's own hook reported another conversation in this pane (/resume, /clear).
		if row["moved"] == "true" {
			return "", remoteCaptureRefusal{remoteRefuse("session "+pane, "its conversation changed since it was recorded", "the engine in this pane reports a conversation other than "+remoteRowID(row)+"; close and reopen the session")}
		}
		if row["detected"] == "true" {
			shell := remoteConversationID("", row["key"])
			if shell == "" {
				return "", remoteCaptureRefusal{remoteNoPaneRecord(pane, "the shell under this conversation has no record of its own")}
			}
			if err := remoteRequire(shell, "session "+pane); err != nil {
				if remoteTemporary(err) {
					return "", remoteCaptureRefusal{err}
				}
				return "", remoteCaptureRefusal{remoteRefuse("session "+pane, "phone access is off for this shell's screen", "the conversation is included but its shell "+shell+" is not, and the screen holds what ran there before")}
			}
		}
		return remotePaneIDFromRow(row), nil
	}
	return "", remoteCaptureRefusal{remotePaneRefusal(pane)}
}
