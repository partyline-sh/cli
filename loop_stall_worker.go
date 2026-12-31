package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var loopWatchProcesses = func() (map[int]jobsObservedProcess, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", "-A", "-ww", "-o", "pid=,pgid=,stat=,lstart=,command=")
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	table := map[int]jobsObservedProcess{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 9 || strings.Contains(fields[2], "Z") {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		pgid, _ := strconv.Atoi(fields[1])
		table[pid] = jobsObservedProcess{PID: pid, PGID: pgid, StartTime: strings.Join(fields[3:8], " "), Command: strings.Join(fields[8:], " ")}
	}
	if len(table) == 0 {
		return nil, fmt.Errorf("process inspection returned no records")
	}
	return table, nil
}

// Compare the complete command with argv Partyline launched. Contractor state
// alone cannot prove liveness: a runner may die before changing "running".
func loopCommandIs(p jobsObservedProcess, argv ...string) bool {
	return strings.Join(strings.Fields(p.Command), " ") == strings.Join(strings.Fields(strings.Join(argv, " ")), " ")
}

func loopController(r *loopRun, phase string, p jobsObservedProcess) bool {
	args := []string{"loop"}
	switch phase {
	case loopBaseline:
		args = append(args, "_round", r.ID, "0")
	case loopChecking, "review":
		args = append(args, "_round", r.ID, strconv.Itoa(r.Round))
	case loopBatchRev:
		args = append(args, "_batchreview", r.ID)
	case loopScopeRev:
		args = append(args, "_scopereview", r.ID)
	default:
		return false
	}
	suffix := " " + strings.Join(args, " ")
	if !strings.HasSuffix(p.Command, suffix) {
		return false
	}
	// An upgrade can move the executable while an existing round is still alive.
	executable := strings.TrimSuffix(p.Command, suffix)
	return executable == selfExe() || filepath.Base(executable) == filepath.Base(selfExe())
}

func loopPhaseAlive(r *loopRun, phase string, table map[int]jobsObservedProcess) bool {
	return loopPhaseAliveAt(r, phase, table, time.Now())
}

func loopPhaseAliveAt(r *loopRun, phase string, table map[int]jobsObservedProcess, now time.Time) bool {
	if phase == loopBaseline || phase == loopChecking {
		if loopCheckAlive(r, phase, table) {
			return true
		}
		for _, p := range table {
			if loopController(r, phase, p) {
				return true
			}
		}
		return false
	}
	if phase != loopBuilding && loopReviewWaiting(r, phase, table, now) {
		return true
	}
	for _, c := range loadContractors() {
		if c.Loop != r.ID || c.Round != r.Round {
			continue
		}
		if phase == loopBuilding {
			if c.ID != r.Builder || c.Role != "builder" {
				continue
			}
		} else {
			if !loopPhaseReviewer(r, phase, c) {
				continue
			}
		}
		for _, p := range table {
			if loopCommandIs(p, c.Argv...) {
				return true
			}
		}
	}
	return false
}

var loopStopWaiter = func(r *loopRun, phase string, table map[int]jobsObservedProcess) error {
	if phase != "review" && phase != loopBatchRev && phase != loopScopeRev {
		return nil
	}
	for _, p := range table {
		if !loopController(r, phase, p) {
			continue
		}
		// The snapshot may be a tick old. Never signal a reused pid.
		if p.StartTime == "" || strings.Join(strings.Fields(processStarted(p.PID)), " ") != p.StartTime {
			continue
		}
		// The waiting review controller was started by an earlier watcher or loop command, not by
		// this process: signal it only from the person's real login session (session_guard.go).
		if err := realSession(); err != nil {
			return err
		}
		if err := syscall.Kill(p.PID, syscall.SIGTERM); err != nil && err != syscall.ESRCH {
			return err
		}
	}
	return nil
}

func loopStartReviewPhase(r *loopRun) bool {
	err := withRunLock(r.ID, func(cur *loopRun) error {
		if cur.State != loopChecking || cur.Round != r.Round {
			return fmt.Errorf("round superseded")
		}
		if cur.CheckPhase == "review" {
			return nil
		}
		cur.CheckPhase = "review"
		return cur.save(loopEvent{Type: "review_started"})
	})
	return err == nil
}

func loopRestartReview(r *loopRun, n int) {
	var checks loopCheckRound
	readLoopJSON(r.ID, fmt.Sprintf("checks-%d.json", n), &checks)
	if checks.Tree == "" || checks.Stale {
		pauseForChecksEnv(r, loopChecking, "the review", "the checked tree is missing")
		return
	}
	r.LastTree, r.reviewed = checks.Tree, true
	loopReviewRound(r, n, latestBrief(r))
}
