package main

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestLoopCheckRecordsProcessAtLaunch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, _ := stallRun(t, loopChecking)
	log, err := os.Create(loopFile(r.ID, "checks-1.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	old := loopCheckStarted
	defer func() { loopCheckStarted = old }()
	loopCheckStarted = func(pid int) string {
		if pid <= 0 {
			t.Fatal("identity inspected before launch")
		}
		return "recorded start"
	}
	// Local shell only; no engine, terminal or network. The short sleep keeps
	// the check alive long enough for its launch identity to be observed.
	c := exec.CommandContext(ctx, "/bin/sh", "-c", "printf check-output; sleep 0.2")
	groupSpawn(c)
	output, err := loopCheckOutput(c, log)
	if err != nil || string(output) != "check-output" {
		t.Fatal(string(output), err)
	}
	var identity loopCheckProcess
	readLoopJSON(r.ID, "checks-1.log.process.json", &identity)
	if identity.PID != c.Process.Pid || identity.PGID != c.Process.Pid || identity.Start != "recorded start" {
		t.Fatalf("missing process identity: %+v", identity)
	}
}

func TestLoopReviewPriorChangesWithBrief(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, _ := stallRun(t, loopChecking)
	brief := latestBrief(r)
	writeLoopJSON(r.ID, loopReviewStateFile, loopReviewState{Round: 1, Tree: "tree", Brief: briefHash(brief), Reviews: 1})
	if _, valid, err := loopReviewPrior(r, 2, brief); err != nil || !valid {
		t.Fatal(valid, err)
	}
	if _, valid, err := loopReviewPrior(r, 2, brief+"\nrevised"); err != nil || valid {
		t.Fatal("old brief's review carried over", valid, err)
	}
}

func TestLoopReviewPriorLegacyInterruptedCount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r, _ := stallRun(t, loopChecking)
	brief := latestBrief(r)
	writeLoopJSON(r.ID, loopReviewStateFile, loopReviewState{Round: 2, Tree: "tree", Brief: briefHash(brief), Reviews: 2})
	prior, valid, err := loopReviewPrior(r, 2, brief)
	if err != nil || valid || prior.Reviews != 1 || prior.Tree != "" {
		t.Fatal("legacy result reused as prior review", prior, valid, err)
	}
}
