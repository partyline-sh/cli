package main

import (
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Tying a history file to the job run that wrote it, so the run is counted once. Only jobs: a job
// run has a worktree of its own and does leave a history file. Loops are never tied (usage_runs.go).

// usageWindow is one run a history file can be tied to exactly: the folder recorded for the run and
// the time it ran.
type usageWindow struct {
	Ref    string    `json:"ref"` // the job run
	What   string    `json:"what"`
	Folder string    `json:"folder"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to,omitzero"` // zero: still running
}

// usageTie marks each history file that belongs to a recorded run: its one folder is the folder
// recorded for the run, and everything in it was written while the run ran. Its tokens are then
// taken from the run's record and not counted a second time. A file that cannot be tied this
// exactly stays a person's session.
func usageTie(ix *usageIndex, now time.Time) {
	byFolder := map[string][]usageWindow{}
	for key, src := range ix.Sources {
		if !strings.HasPrefix(key, "job:") {
			continue
		}
		for _, w := range src.Windows {
			byFolder[filepath.Clean(w.Folder)] = append(byFolder[filepath.Clean(w.Folder)], w)
		}
	}
	for _, ws := range byFolder {
		sort.Slice(ws, func(i, j int) bool { return ws[i].Ref < ws[j].Ref })
	}
	for _, src := range ix.Sources {
		src.Tied = ""
		if src.Folder == "" || src.Mixed || src.First.IsZero() || len(src.Windows) > 0 {
			continue
		}
		for _, w := range byFolder[filepath.Clean(src.Folder)] {
			to := w.To
			if to.IsZero() {
				to = now
			}
			if !src.First.Before(w.From) && !src.Last.After(to) {
				src.Tied = w.What
				break
			}
		}
	}
}
