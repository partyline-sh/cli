package main

import "io"

// Which form boundaries.json is written in. A ptln from before boundaries held several folders
// reads only the older form (one folder per entry, its name as "label"); the newer form is a file
// it cannot read, and it refuses every launch until it is upgraded. So the older form is written
// whenever it can say everything: while every boundary has exactly one folder. That covers every
// write, the ones a command makes and the one that records where a moved repository now is
// (followMoved). The newer form is written once a boundary has no folder or several, and the
// command that does it says so (boundaryFormNote).

// oldShape: every boundary has exactly one folder, so the older form holds them all.
func oldShape(groups []boundaryGroup) bool {
	for _, g := range groups {
		if len(g.Folders) != 1 {
			return false
		}
	}
	return true
}

// boundaryFormNote tells the person when a change moved the file to the newer form.
func boundaryFormNote(before, after []boundaryGroup, out io.Writer) {
	if oldShape(before) && !oldShape(after) {
		_, _ = io.WriteString(out, "The boundaries file now holds a boundary with no folder or several, which a ptln older than this one cannot read: it would refuse every launch until upgraded.\n")
	}
}
