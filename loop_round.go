package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A round: the session says it is ready, partyline runs the approved checks on the work, then (only
// if no check newly fails) has other models review it. Whatever needs the session goes to its
// inbox. Rounds run detached (`ptln loop _round`), so they outlive the command and the turn.

// loopReady is `ptln loop ready <id> --report <file>`.
func loopReady(args []string) {
	f, rest := parseLoopFlags(args)
	r := mustLoop(rest)
	if f.report == "" {
		fatal(fmt.Errorf("usage: ptln loop ready %s --report <file>\n\nreport template:\n\n%s", r.ID, loopReportTemplate))
	}
	if err := validateReport(f.report); err != nil {
		fatal(err)
	}
	for _, line := range arbitratePending(r.ID) { // a dispute whose ruling was left unfinished
		fmt.Println(line)
	}
	round, err := loopStartRound(r.ID, f.report)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("round %d started: checks, then review. Do not edit files until it reports. %s\n", round, loopAdvice(r))
}

// loopStartRound moves a building run to checking and starts the round, under the run's lock, so a
// brief revision cannot land between the check and the transition (the revision would otherwise be
// overwritten and the round would run against an unapproved brief).
func loopStartRound(id, report string) (int, error) {
	round := 0
	err := withRunLock(id, func(r *loopRun) error {
		if r.State != loopBuilding {
			return fmt.Errorf("loop %s is %s; ready is for when it is building. %s", r.ID, r.State, loopNextStep(r))
		}
		if err := r.checkConfig(); err != nil {
			return err
		}
		if n := len(pendingRulings(r.ID)); n > 0 {
			return fmt.Errorf("loop %s: the arbiter has not ruled on %d disputed finding(s) yet; a round reviews only decided disputes", r.ID, n)
		}
		if r.Round >= loopMaxRounds {
			_ = failRoundLimit(r, "submission attempted at the round limit")
			return fmt.Errorf("loop %s: %s; the user decides what happens next", r.ID, r.Note)
		}
		r.Round++
		r.BuildFails = 0
		round = r.Round
		if err := os.WriteFile(loopFile(r.ID, fmt.Sprintf("ready-%d.md", r.Round)), []byte(report), 0o600); err != nil {
			return err
		}
		if err := r.set(loopChecking, fmt.Sprintf("round %d: checks, then review", r.Round), "ready", nil); err != nil {
			return err
		}
		return launchLoopRound(r, r.Round)
	})
	return round, err
}

// launchLoopRound leaves the round resumable if starting its detached process fails.
// The caller holds the run lock after recording the new phase.
func launchLoopRound(r *loopRun, n int) error {
	if err := spawnRound(r.ID, n); err != nil {
		r.PausedFrom = r.State
		note := fmt.Sprintf("paused: could not start round %d: %v; `ptln loop resume %s` retries it", n, err, r.ID)
		if saveErr := r.set(loopPaused, note, "paused", map[string]any{"reason": "round_launch"}); saveErr != nil {
			return fmt.Errorf("%s (could not record pause: %w)", note, saveErr)
		}
		_ = loopPost(r.ID, note)
		return fmt.Errorf("%s", note)
	}
	return nil
}

// loopRoundMain is the hidden `ptln loop _round <id> <n>`; round 0 is the baseline.
func loopRoundMain(args []string) {
	if len(args) != 2 {
		fatal(fmt.Errorf("usage: ptln loop _round <id> <n>"))
	}
	n, _ := strconv.Atoi(args[1])
	r := mustLoop(args[:1])
	f, err := os.OpenFile(loopFile(r.ID, "round.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		fatal(err)
	}
	r = mustLoop(args[:1])
	// A round runs only from the state that legitimately starts it: the baseline after the person's
	// approval, round n after the session's n-th `ready`. Otherwise this hidden command would be a
	// way for a session to skip approval.
	switch {
	case n == 0 && r.State == loopBaseline:
	case n > 0 && r.State == loopChecking && r.Round == n:
	default:
		fatal(fmt.Errorf("loop %s is %s at round %d; round %d cannot run now", r.ID, r.State, r.Round, n))
	}
	if n == 0 {
		if !waitForDisk(r, os.Stdout) {
			return
		}
		loopBaselineRound(r)
		return
	}
	if loopHasReviewPhase(r) {
		loopRestartReview(r, n)
		return
	}
	loopRunRound(r, n)
}

func loopBaselineRound(r *loopRun) {
	if reason := browserPreflight(r); reason != "" {
		pauseForChecksEnv(r, loopBaseline, "the browser probe", reason)
		return
	}
	started := time.Now()
	res := runLoopBaselineChecks(r, time.Now())
	loopPhaseDone(r, "baseline_checks", started)
	if problem := checksEnvProblem(r.Repo, res); problem != "" {
		pauseForChecksEnv(r, loopBaseline, "the baseline", problem)
		return
	}
	if res.Stale || res.Tree == "" {
		pauseForChecksEnv(r, loopBaseline, "the baseline", "the checkout did not stay on a measurable tree")
		return
	}
	if len(res.Checks) != len(r.Checks) {
		pauseForChecksEnv(r, loopBaseline, "the baseline", "the check runner returned incomplete results")
		return
	}
	writeLoopJSON(r.ID, "baseline.json", res)
	var failing []string
	for _, c := range res.Checks {
		if c.Exit != 0 {
			failing = append(failing, fmt.Sprintf("`%s` (exit %d)", c.Cmd, c.Exit))
		}
	}
	msg := "The user approved the brief. Start building now.\n\n"
	if len(failing) > 0 {
		msg += "Before your change, these checks already fail. Only failures reproduced from the baseline can be ignored:\n- " + strings.Join(failing, "\n- ") + "\n\n"
	}
	msg += fmt.Sprintf("When the work meets the brief, write a report with these sections and run `ptln loop ready %s --report <file>`:\n\n%s", r.ID, loopReportTemplate)
	task := "Build the step described by the brief."
	if len(failing) > 0 {
		task += "\n\nBefore your change, these checks already fail. Only failures reproduced from the baseline can be ignored:\n- " + strings.Join(failing, "\n- ")
	}
	roundApplyTask(r, loopBuilding, "building", "baseline_done", map[string]any{"already_failing": len(failing)}, msg, task)
}

// roundApply saves a round's outcome, and posts msg, only if the run is still where the round
// found it: the round ran for minutes on its own copy, and a stop made meanwhile must stand.
func roundApply(r *loopRun, state, note, ev string, data map[string]any, msg string) {
	roundApplyTask(r, state, note, ev, data, msg, msg)
}

// roundApplyTask is roundApply where a builder-driven step gets task, for its next builder, instead
// of the session getting msg.
func roundApplyTask(r *loopRun, state, note, ev string, data map[string]any, msg, task string) {
	_ = withRunLock(r.ID, func(cur *loopRun) error {
		if cur.State != r.State || cur.Round != r.Round {
			return nil
		}
		// The recheck is used up only by a round that reviewed a tree.
		if r.reviewed {
			cur.LastTree, cur.Recheck = r.LastTree, false
		}
		if state == loopBuilding && cur.Round >= loopMaxRounds {
			return failRoundLimit(cur, note)
		}
		if state == loopBuilding && builderDriven(cur) {
			msg = builderHandOff(cur, note, task)
		}
		if err := cur.set(state, note, ev, data); err != nil {
			return err
		}
		if state == loopFailed && cur.Batch != "" {
			batchStepFailed(cur)
		}
		if msg != "" {
			return loopPost(cur.ID, msg)
		}
		return nil
	})
}

// The caller holds the run lock. The checkout, reports and findings remain available to the operator.
func failRoundLimit(r *loopRun, reason string) error {
	r.Builder = ""
	note := fmt.Sprintf("%d rounds without passing: %s", r.Round, reason)
	if err := r.set(loopFailed, note, "failed", map[string]any{"reason": "round_limit"}); err != nil {
		return err
	}
	if r.Batch != "" {
		batchStepFailed(r)
	}
	return loopPost(r.ID, fmt.Sprintf("%s. The checkout and review evidence are retained for your decision. Inspect `ptln loop status %s` before starting a fresh approved step.", note, r.ID))
}

// batchStepFailed ends the batch a failed step belongs to, and puts any findings deferred so far to
// the person for their ruling.
func batchStepFailed(r *loopRun) {
	_ = withBatch(r.Batch, func(b *loopBatch) error {
		b.Failed = true
		if anyDeferred(b) && r.Step <= len(b.Briefs) {
			head, _ := gitMem(r.Repo, "rev-parse", "HEAD")
			_, err := startDeferredReview(r, b, head)
			return err
		}
		return nil
	})
}

func loopRunRound(r *loopRun, n int) {
	back := func(note, msg string) {
		backTask(r, n, note, msg, msg)
	}
	log := loopFile(r.ID, fmt.Sprintf("checks-%d.log", n))
	brief := latestBrief(r)
	acceptance := briefAcceptance(brief)
	if r.LastTree != "" && !r.Recheck {
		candidate, err := workTreeID(r.Repo)
		if err != nil {
			pauseForChecksEnv(r, loopChecking, fmt.Sprintf("round %d", n), err.Error())
			return
		}
		if candidate == r.LastTree && !newAcceptanceEvidence(r, n, acceptance) {
			roundApply(r, loopFailed, fmt.Sprintf("round %d changed nothing since round %d", n, n-1), "failed", nil,
				"This round's work is identical to the previous round's, so the loop stopped. The user decides what happens next.")
			return
		}
	}
	cmds := append([]string(nil), r.Checks...)
	ordinary := len(cmds)
	indexes := make(map[string]int, len(cmds))
	for i, cmd := range cmds {
		indexes[strings.TrimSpace(cmd)] = i
	}
	for _, a := range acceptance {
		key := strings.TrimSpace(a.Value)
		if _, exists := indexes[key]; a.Kind == "run" && !exists {
			indexes[key] = len(cmds)
			cmds = append(cmds, a.Value)
		}
	}
	started := time.Now()
	res := runLoopChecksFor(r, cmds, log)
	loopPhaseDone(r, "submission_checks", started)
	writeLoopJSON(r.ID, fmt.Sprintf("checks-%d.json", n), res)
	if res.Stale || res.Tree == "" {
		pauseForChecksEnv(r, loopChecking, fmt.Sprintf("round %d", n), "files changed during the checks or the checked tree could not be measured")
		return
	}
	if problem := checksEnvProblem(r.Repo, res); problem != "" {
		pauseForChecksEnv(r, loopChecking, fmt.Sprintf("round %d", n), problem)
		return
	}
	if len(res.Checks) != len(cmds) {
		pauseForChecksEnv(r, loopChecking, fmt.Sprintf("round %d", n), "the check runner returned incomplete results")
		return
	}
	if reason := browserEvidence(brief, res.Checks); reason != "" {
		pauseForChecksEnv(r, loopChecking, "browser verification", reason)
		return
	}
	r.LastTree, r.reviewed = res.Tree, true

	var baseline loopCheckRound
	readLoopJSON(r.ID, "baseline.json", &baseline)
	failed := make(map[string]bool)
	failures := newFailures(res.Checks[:ordinary], baseline.Checks)
	for _, c := range failures {
		failed[strings.TrimSpace(c.Cmd)] = true
	}
	for _, a := range acceptance {
		switch a.Kind {
		case "run":
			key := strings.TrimSpace(a.Value)
			if c := res.Checks[indexes[key]]; c.Exit != 0 && !failed[key] {
				failures = append(failures, c)
				failed[key] = true
			}
		}
	}
	files, missingFiles := readAcceptanceEvidence(r.Repo, acceptance)
	if len(files) > 0 || len(missingFiles) > 0 {
		writeLoopJSON(r.ID, fmt.Sprintf("evidence-%d.json", n), loopEvidence{Tree: res.Tree, Files: files})
	}
	failures = append(failures, missingFiles...)
	if len(failures) > 0 {
		var previous []loopCheck
		readLoopJSON(r.ID, fmt.Sprintf("check-failures-%d.json", n-1), &previous)
		writeLoopJSON(r.ID, fmt.Sprintf("check-failures-%d.json", n), failures)
		if n < loopMaxRounds && repeatedCheckFailures(failures, previous) {
			pauseForChecksEnv(r, loopChecking, fmt.Sprintf("round %d", n), "the same check failures occurred in two submissions; investigate before retrying\n\n"+formatLoopChecks(failures))
			return
		}
		back(fmt.Sprintf("round %d: %d check(s) failing", n, len(failures)), "These checks have new failures or are required by acceptance:\n\n"+formatLoopChecks(failures))
		return
	}
	loopReviewRound(r, n, brief)
}

func newAcceptanceEvidence(r *loopRun, n int, acceptance []loopAcceptance) bool {
	var previous loopEvidence
	readLoopJSON(r.ID, fmt.Sprintf("evidence-%d.json", n-1), &previous)
	if previous.Tree != r.LastTree {
		return false
	}
	current, _ := readAcceptanceEvidence(r.Repo, acceptance)
	return len(current) > 0 && !maps.Equal(previous.Files, current)
}

func repeatedCheckFailures(now, previous []loopCheck) bool {
	if len(now) != len(previous) {
		return false
	}
	for i, c := range now {
		if c.Cmd != previous[i].Cmd || !knownCheckFailure(c, previous[i]) || !knownCheckFailure(previous[i], c) {
			return false
		}
	}
	return len(now) > 0
}

func loopPhaseDone(r *loopRun, phase string, started time.Time) {
	reviewEvent(r, "phase_done", map[string]any{"round": r.Round, "phase": phase, "elapsed_ms": time.Since(started).Milliseconds()})
}

// backTask sends round n's work back: the session gets msg with how to submit again, a
// builder-driven step's next builder gets task.
func backTask(r *loopRun, n int, note, msg, task string) {
	roundApplyTask(r, loopBuilding, note, "round_done", nil, msg+fmt.Sprintf("\n\nFix this, then run `ptln loop ready %s --report <file>` again (round %d of %d used).", r.ID, n, loopMaxRounds),
		task+fmt.Sprintf("\n\n(Round %d of %d used.)", n, loopMaxRounds))
}

func formatLoopChecks(cs []loopCheck) string {
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "$ %s   (exit %d)\n%s\n\n", c.Cmd, c.Exit, c.Tail)
	}
	return strings.TrimSpace(b.String())
}

func latestBrief(r *loopRun) string {
	b, _ := os.ReadFile(loopFile(r.ID, fmt.Sprintf("brief-%d.md", r.Revision)))
	return string(b)
}

// writeLoopJSON replaces a run's file whole: a reader in another process (a contractor reading
// the pending rulings while its claimer updates them) never sees it half written.
func writeLoopJSON(id, name string, v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	f, err := os.CreateTemp(loopDir(id), "."+name+".*")
	if err != nil {
		return
	}
	_, werr := f.Write(b)
	if cerr := f.Close(); werr == nil && cerr == nil {
		_ = os.Rename(f.Name(), loopFile(id, name))
		return
	}
	_ = os.Remove(f.Name())
}

func readLoopJSON(id, name string, v any) {
	if b, err := os.ReadFile(loopFile(id, name)); err == nil {
		_ = json.Unmarshal(b, v)
	}
}
