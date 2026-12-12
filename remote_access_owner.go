package main

import "strings"

func remoteContractorAccess(c *contractor, action string) error {
	if err := remoteRequire("loops", action); err != nil {
		return err
	}
	owner := remoteContractorOwner(c)
	if owner == "" {
		return remoteRefuse(action, "its owner is not included", "contractor "+c.ID+": no conversation is recorded as owning it")
	}
	if err := remoteRequire(owner, action); err != nil {
		if remoteTemporary(err) {
			return err
		}
		return remoteRefuse(action, "its owner is not included", "contractor "+c.ID+": phone access is off for its owner "+owner)
	}
	return nil
}

// A contractor's screen belongs to the one pane saved when Partyline opened it, and only while
// that contractor is running: a finished record can name a pane id that tmux has since given to
// something else. Two running records naming one pane prove nothing.
func remoteContractorForPane(row map[string]string) (*contractor, error) {
	var found *contractor
	for _, c := range loadContractors() {
		if c.State != "running" || c.Pane == "" || c.Pane != row["pane"] || c.Window != row["window"] {
			continue
		}
		if found != nil {
			return nil, remoteNoPaneRecord(row["pane"], "more than one running contractor record names this pane")
		}
		found = c
	}
	if found == nil {
		return nil, remoteNoPaneRecord(row["pane"], "no running contractor is recorded for this exact pane")
	}
	return found, nil
}

// Pane numbers are reusable and do not prove who owns a saved contractor.
// Prefer the loop's conversation identity; older records need an engine-qualified
// conversation Parent. Terminal and pane identities are never contractor owners.
func remoteContractorOwner(c *contractor) string {
	if c.Loop != "" {
		r, err := loadLoopRun(c.Loop)
		if err != nil {
			return ""
		}
		id := ""
		for _, key := range r.Session {
			if key == "" || strings.HasPrefix(key, "new-") || strings.HasPrefix(key, "terminal:") || strings.HasPrefix(key, "pane:") || strings.HasPrefix(key, "phone:") {
				continue
			}
			candidate := remoteConversationID(r.SessionEngine, key)
			if !remoteContractorConversationOwner(candidate) || id != "" && id != candidate {
				return ""
			}
			id = candidate
		}
		return id
	}
	if remoteContractorConversationOwner(c.Parent) {
		return c.Parent
	}
	return "" // Historical bare parents have no durable engine ownership.
}

func remoteContractorConversationOwner(id string) bool {
	engine, key, ok := strings.Cut(id, ":")
	return ok && validRemoteAccessID(id) && !declaredShell(engine) &&
		engine != "terminal" && engine != "pane" && engine != "phone" && !strings.HasPrefix(key, "new-")
}
