package main

import "io"

// Which form boundaries.json is written in. A ptln from before boundaries held several folders
// reads only the older form (one folder per entry, its name as "label"); the newer form is a file
// it cannot read, and it refuses every launch until it is upgraded. So the older form is written
// whenever every boundary has one folder and limits MCP. Engine/model any modes are projected
// to legacy lists, with their modes preserved separately (boundary_legacy.go). That covers every
// write, the ones a command makes and the one that records where a moved repository now is
// (followMoved). MCP any mode, no folder or several requires the newer form, and the
// command that does it says so (boundaryFormNote).

// oldShape: one folder and limited MCP, so the old reader can read the projection.
func oldShape(groups []boundaryGroup) bool {
	for _, g := range groups {
		if len(g.Folders) != 1 || g.MCPMode == policyAny {
			return false
		}
	}
	return true
}

// boundaryFormNote tells the person when a change moved the file to the newer form.
func boundaryFormNote(before, after []boundaryGroup, out io.Writer) {
	if oldShape(before) && !oldShape(after) || !boundaryHasMCPAny(before) && boundaryHasMCPAny(after) {
		cause := "several folders"
		for _, g := range after {
			if len(g.Folders) == 0 {
				cause = "no folder"
				break
			}
		}
		if !boundaryHasMCPAny(before) && boundaryHasMCPAny(after) {
			cause = "MCP not limited"
		}
		_, _ = io.WriteString(out, "The boundaries file now holds a boundary with "+cause+", which a ptln older than this one cannot read: it would refuse every launch until upgraded.\n")
	}
}

func boundaryHasMCPAny(groups []boundaryGroup) bool {
	for _, g := range groups {
		if g.MCPMode == policyAny {
			return true
		}
	}
	return false
}
