package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// `ptln boundary check` lists, beside the sessions in partyline's panes, a loop's running
// contractors, running jobs, and claude or codex sessions its records show active outside the
// panes; what started before the boundaries last changed needs a restart. It says that sessions
// partyline has no record of cannot be listed. `ptln boundary add` lists those that need one.
func TestRestartListingCoversContractorsJobsAndSessionsOutsideThePanes(t *testing.T) {
	_, _, outside := blockFixture(t)
	before := time.Now().Add(-time.Hour)
	if err := os.Chtimes(boundariesPath(), time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	c := &contractor{ID: "c0ffee01", Role: "builder", Window: "@7", State: "running", Started: before, Dir: outside}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	if err := (&contractor{ID: "c0ffee02", Role: "reviewer", State: "done", Started: before}).save(); err != nil {
		t.Fatal(err)
	}
	store := jobs.Store{Root: filepath.Join(stateDir(), "jobs", "runs")}
	for _, r := range []jobs.Run{{ID: "run-1", JobID: "nightly", State: jobs.Running, Started: before}, {ID: "run-2", JobID: "nightly", State: jobs.Succeeded, Started: before}} {
		if err := store.Save(r); err != nil {
			t.Fatal(err)
		}
	}
	saveLauncherCache([]aiSession{
		{Tool: "claude", ID: "in-terminal", Cwd: outside, LastActive: time.Now()},
		{Tool: "claude", ID: "in-a-pane", Cwd: outside, LastActive: time.Now()},
		{Tool: "claude", ID: "idle", Cwd: outside, LastActive: before},
	}, map[string]bool{"in-a-pane": true})

	check, _ := runBoundary("", "check", outside)
	for _, want := range []string{
		"  contractor c0ffee01 (builder, window @7 of the contractor tmux session)  restart needed: it started before the boundaries last changed",
		"  job nightly run run-1  restart needed: it started before the boundaries last changed",
		"  claude session in-terminal (active outside partyline's panes)  restart needed unless it started after the boundaries last changed",
		readBlockNoRecord,
	} {
		if !strings.Contains(check, want) {
			t.Errorf("check does not say %q:\n%s", want, check)
		}
	}
	for _, not := range []string{"c0ffee02", "run-2", "in-a-pane", "idle"} {
		if strings.Contains(check, not) {
			t.Errorf("check lists %s, which is not running outside the panes:\n%s", not, check)
		}
	}
	var said strings.Builder
	if n := uncoveredSessions(&said); n != 3 || !strings.Contains(said.String(), "contractor c0ffee01") {
		t.Errorf("boundary add would list %d:\n%s", n, said.String())
	}
}
