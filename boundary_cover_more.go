package main

import (
	"os"
	"path/filepath"
	"slices"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// What else partyline started that may still be running with the access it had: a loop's
// contractors (each in a window of the contractor session), jobs, and claude or codex sessions
// its records show active outside its panes (resumed in a terminal). None of them records what
// it was kept from, so each is judged by when it started against when the boundaries last
// changed. What partyline has no record of cannot be listed, and the report says so.

// readBlockNoRecord ends every listing of running sessions.
const readBlockNoRecord = "Sessions partyline has no record of (started in a terminal or by another tool) cannot be listed here, and are not covered.\n"

// otherRunning is one line for each such run that is going now: who it is, and its state.
func otherRunning() []string {
	changed := time.Time{}
	if info, err := os.Stat(boundariesPath()); err == nil {
		changed = info.ModTime()
	}
	state := func(started time.Time) string {
		if started.Before(changed) {
			return "restart needed: it started before the boundaries last changed (" + changed.Format(time.RFC3339) + ")"
		}
		return "started after the boundaries last changed; partyline records no list of what it was kept from, so a worktree or copy that appeared since may be readable to it"
	}
	var out []string
	for _, c := range loadContractors() {
		if c.State == "running" {
			out = append(out, "contractor "+c.ID+" ("+c.Role+", window "+c.Window+" of the contractor tmux session)  "+state(c.Started))
		}
	}
	runs, _, _ := jobs.Store{Root: filepath.Join(stateDir(), "jobs", "runs")}.Page(nil, 500)
	for _, r := range runs {
		if r.State == jobs.Running {
			out = append(out, "job "+r.JobID+" run "+r.ID+"  "+state(r.Started))
		}
	}
	all, live, _ := loadLauncherSnapshot()
	for _, s := range all {
		if slices.Contains([]string{"claude", "codex"}, s.Tool) && !live[s.ID] && time.Since(s.LastActive) < 2*time.Minute {
			out = append(out, s.Tool+" session "+s.ID+" (active outside partyline's panes)  restart needed unless it started after the boundaries last changed: when it started is not recorded, and partyline may not have started it")
		}
	}
	return out
}
