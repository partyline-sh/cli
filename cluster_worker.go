package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/cluster"
	"partyline.sh/partyline/internal/jobs"
)

// Only a sanitized receipt leaves this machine. The intent and chosen run ID
// reach disk before Start. A crash in that gap holds the attempt for inspection.
type clusterStart struct{ TaskID, RunID, Repo, Head string }

type clusterJournal struct {
	Task    cluster.Task
	RunID   string
	Receipt *clusterReceipt
}

func (n clusterNode) workerLoop(ctx context.Context, c clusterConfig) error {
	lock, err := os.OpenFile(filepath.Join(n.dir, "worker.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("worker service already running")
	}
	// A headless worker has no interactive watcher. Keep cleanup independent
	// of network polls so a disconnected worker can still release scratch.
	go workerCleanup(ctx)
	accountCtx, stopAccounts := context.WithCancel(ctx)
	defer stopAccounts()
	go n.workerAccountLoop(accountCtx, c)
	var previous string
	for {
		err = n.workerTick(ctx, c)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if msg != "" && msg != previous {
			fmt.Fprintln(os.Stderr, jobsText(msg))
		}
		previous = msg
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(15 * time.Second):
		}
	}
}

func (n clusterNode) workerTick(ctx context.Context, c clusterConfig) error {
	path := filepath.Join(n.dir, "assignment.json")
	var journal clusterJournal
	if err := readJobsJSON(path, &journal); err != nil {
		return err
	}
	defs, err := n.approvedJobs()
	if err != nil {
		return err
	}
	browserReady := n.filterClusterJobs(ctx, defs, time.Now())
	eligible, _ := clusterSpecs(defs)
	if journal.Task.ID == "" {
		loops, err := n.loopOffers()
		if err != nil {
			return err
		}
		eligible = append(eligible, loops...)
	}
	var available *int64
	if free, err := freeGB(n.home); err == nil {
		v := int64(free * 1e9)
		available = &v
	}
	if journal.Task.ID != "" {
		// Send a completed receipt before asking for the next task. Replaying it
		// after an interrupted acknowledgement cannot start the job again.
		if journal.Receipt == nil {
			receipt, err := n.observe(journal)
			if err != nil && !errors.Is(err, errClusterUncertain) {
				return err
			}
			if receipt != nil {
				journal.Receipt = receipt
				if err = writeJobsJSON(path, journal); err != nil {
					return err
				}
			}
		}
		if journal.Receipt != nil {
			if err = clusterCall(ctx, c, "/finish", journal.Receipt, nil); err != nil {
				return err
			}
			return os.Remove(path)
		}
		eligible = nil // a local intent also holds capacity after a coordinator restore
	}
	task, err := pollOffers(ctx, c, clusterPoll{BrowserReady: browserReady, Version: version, Available: available, Eligible: eligible, Health: workerHealth()})
	if err != nil {
		return err
	}
	if journal.Task.ID != "" {
		if task == nil || task.ID != journal.Task.ID || task.Attempt != journal.Task.Attempt {
			return errClusterUncertain
		}
		if cluster.IsLoop(task.Job) {
			_, err = n.observeClusterLoop(*task)
			return err
		}
		// Only the live coordinator can authorize this attempt to publish. A
		// disconnected worker leaves the validated result and pending delivery on disk.
		a := n.jobsActions()
		run, e := a.store.Peek(task.Job, journal.RunID)
		if e != nil {
			return errClusterUncertain
		}
		if run.ClusterTask != journal.Task.ID {
			return errClusterUncertain
		}
		if run.State.Terminal() && !run.HoldsLock() && run.Notify != nil && run.Notify.Status == "pending" && len(run.Notify.Parts) == 0 {
			return a.runner.(*localJobsRunner).deliverNotification(ctx, run.ID, false)
		}
		_, err = n.observe(journal)
		return err
	}
	if task == nil {
		return nil
	}
	if task.State != "assigned" || task.Worker != cluster.Fingerprint(c.Token) || task.Attempt != 1 || task.ID != cluster.TaskID(task.Job, task.Slot) {
		return errors.New("invalid coordinator assignment")
	}
	if cluster.IsLoop(task.Job) {
		return n.startClusterLoop(*task, available)
	}
	j, ok := defs[task.Job]
	journal = clusterJournal{Task: *task, RunID: jobsRandomID()}
	if !ok || j.spec != task.Spec || !clusterValidSlot(j.row.Def, task.Slot, time.Now()) || available == nil || *available < loopMinFreeGB*1e9 {
		journal.Receipt = clusterOutcome(*task, "missed", "", nil)
		return writeJobsJSON(path, journal)
	}
	// The per-slot intent survives successful acknowledgements. A restored or
	// replaced coordinator can never make this host repeat an accepted slot.
	oldPath := filepath.Join(n.dir, "attempts", task.ID+".json")
	var old clusterJournal
	if err = readJobsJSON(oldPath, &old); err != nil {
		return err
	}
	if old.Task.ID != "" {
		return writeJobsJSON(path, old)
	}
	if err = persistClusterJobIntent(oldPath, path, journal, syncClusterDir); err != nil {
		return err
	}
	a := n.jobsActions()
	err = withJobsFileLock(filepath.Join(a.dir, "service.lock"), func() error {
		var paused map[string]bool
		if err := readJobsJSON(filepath.Join(a.dir, "paused.json"), &paused); err != nil {
			return err
		}
		if paused[task.Job] || !a.approvals.Approved(j.row.Def) {
			return jobs.ErrNotApproved
		}
		raw, err := os.ReadFile(jobsYAMLPath(j.row.Repo))
		if err != nil {
			return err
		}
		file, err := jobs.Parse(raw)
		if err != nil {
			return err
		}
		d, err := jobsDefinition(j.row.Repo, j.row.Def.RepoID, file, j.row.Def.Job.Name)
		if err != nil {
			return err
		}
		if d.Hash() != task.Definition {
			return jobs.ErrNotApproved
		}
		pin, err := clusterPin(j.row)
		if err != nil || pin != task.Head {
			return jobs.ErrNotApproved
		}
		runner := a.runner.(*localJobsRunner)
		_, err = runner.startPinned(ctx, d, jobs.StartOptions{Slot: jobsSlot(task.Slot)}, &clusterStart{task.ID, journal.RunID, j.row.Repo, task.Head})
		return err
	})
	if err != nil {
		_, readErr := a.store.Get(task.Job, journal.RunID)
		if errors.Is(readErr, jobs.ErrNoRun) {
			// Start returned to this process and never saved a run. The supervisor
			// launch happens strictly after the first Save, so this is a known failure.
			journal.Receipt = clusterOutcome(*task, "failed", "", nil)
			if saveErr := writeJobsJSON(path, journal); saveErr != nil {
				return saveErr
			}
		}
	}
	return err
}

// The caller may launch only after both renamed files and the attempts
// directory entry itself are durable across a host power loss.
func persistClusterJobIntent(attemptPath, assignmentPath string, journal clusterJournal, syncDir func(string) error) error {
	if err := writeJobsJSON(attemptPath, journal); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(attemptPath)); err != nil {
		return err
	}
	if err := writeJobsJSON(assignmentPath, journal); err != nil {
		return err
	}
	return syncDir(filepath.Dir(assignmentPath))
}

func clusterOutcome(t cluster.Task, state, delivery string, tokens *cluster.Tokens) *clusterReceipt {
	return &clusterReceipt{cluster.Result{ID: t.ID, Attempt: t.Attempt, State: state, Delivery: delivery}, cluster.Generation{Source: t.ID, Generation: 1, Tokens: tokens}}
}
func (n clusterNode) observe(j clusterJournal) (*clusterReceipt, error) {
	if cluster.IsLoop(j.Task.Job) {
		return n.observeClusterLoop(j.Task)
	}
	a := n.jobsActions()
	run, err := a.runner.(*localJobsRunner).getForJob(j.Task.Job, j.RunID)
	if errors.Is(err, jobs.ErrNoRun) {
		return nil, errClusterUncertain
	}
	if err != nil {
		return nil, err
	}
	if run.DefinitionHash != j.Task.Definition || run.Slot != jobsSlot(j.Task.Slot) {
		return nil, errClusterUncertain
	}
	if !run.State.Terminal() {
		return nil, nil
	}
	if run.HoldsLock() {
		return nil, errClusterUncertain
	}
	delivery := ""
	if run.Notify != nil {
		delivery = run.Notify.Status
		switch delivery {
		case "delivered", "failed", "skipped", "partial":
			for _, p := range run.Notify.Parts {
				if p.Status == "sending" || p.Status == "uncertain" {
					return nil, errClusterUncertain
				}
			}
		case "pending":
			if len(run.Notify.Parts) > 0 {
				return nil, errClusterUncertain
			}
			return nil, nil
		default:
			return nil, errClusterUncertain
		}
	}
	var summary jobs.ActivitySummary
	if err = readJobsJSON(filepath.Join(a.store.Dir(run.JobID, run.ID), "activity-summary.json"), &summary); err != nil {
		return nil, err
	}
	return clusterOutcome(j.Task, string(run.State), delivery, clusterTokens(summary.Tokens)), nil
}

// reconcile records an operator's disposition after consulting the local run
// and destination. It never releases a live supervisor or starts a replacement.
func (n clusterNode) reconcile(id, delivery string) error {
	if delivery != "loop-stopped" && delivery != "delivered" && delivery != "failed" && delivery != "partial" && delivery != "skipped" && delivery != "unknown" {
		return errors.New("record delivered, failed, partial, skipped or unknown")
	}
	lock, err := os.OpenFile(filepath.Join(n.dir, "worker.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("stop the worker service before reconciling its assignment")
	}
	path := filepath.Join(n.dir, "assignment.json")
	var j clusterJournal
	if err = readJobsJSON(path, &j); err != nil {
		return err
	}
	if j.Task.ID == "" || j.Task.ID != id || j.Receipt != nil {
		return errors.New("no matching unresolved worker assignment")
	}
	if cluster.IsLoop(j.Task.Job) {
		if delivery != "loop-stopped" {
			return errors.New("use ptln cluster loop reconcile for this assignment")
		}
		return n.reconcileLoop(j, path)
	}
	if delivery == "loop-stopped" {
		return errors.New("expected a loop assignment")
	}
	a := n.jobsActions()
	run, err := a.store.Get(j.Task.Job, j.RunID)
	if errors.Is(err, jobs.ErrNoRun) {
		if delivery != "unknown" && delivery != "skipped" {
			return errors.New("no local run exists to confirm delivery")
		}
		j.Receipt = clusterOutcome(j.Task, "unknown", delivery, nil)
	} else {
		if err != nil {
			return err
		}
		if run.ClusterTask != j.Task.ID || !run.State.Terminal() || run.HoldsLock() {
			return errors.New("finish or explicitly accept the local run before reconciliation")
		}
		var supervisor jobsSupervisor
		if err = readJobsJSON(filepath.Join(a.store.Dir(run.JobID, run.ID), "supervisor.json"), &supervisor); err != nil {
			return err
		}
		if jobsSupervisorAlive(a.store.Dir(run.JobID, run.ID), supervisor) {
			return errors.New("the local supervisor is still active")
		}
		if run.Notify == nil && delivery != "skipped" {
			return errors.New("this run has no configured delivery")
		}
		if run.Notify != nil && (run.Notify.Status == "delivered" || run.Notify.Status == "skipped") && delivery != run.Notify.Status {
			return errors.New("recorded delivery already has a confirmed outcome")
		}
		var summary jobs.ActivitySummary
		if err = readJobsJSON(filepath.Join(a.store.Dir(run.JobID, run.ID), "activity-summary.json"), &summary); err != nil {
			return err
		}
		j.Receipt = clusterOutcome(j.Task, string(run.State), delivery, clusterTokens(summary.Tokens))
	}
	return writeJobsJSON(path, j)
}
func clusterTokens(t *jobs.TokenUsage) *cluster.Tokens {
	if t == nil {
		return nil
	}
	return &cluster.Tokens{Input: t.Input, CacheWrite: t.CacheWrite, CacheRead: t.CacheRead, Output: t.Output}
}

// Stay below the poll count and request size limits, including long branch
// names. Stop immediately on the first assignment, even if more offers remain.
func pollOffers(ctx context.Context, c clusterConfig, p clusterPoll) (*cluster.Task, error) {
	rest := p.Eligible
	for {
		count, size := 0, 0
		for _, spec := range rest {
			b, err := json.Marshal(spec)
			if err != nil {
				return nil, err
			}
			if count >= 256 || size+len(b) > 120<<10 {
				break
			}
			count++
			size += len(b) + 1
		}
		if count == 0 && len(rest) > 0 {
			return nil, errors.New("worker offer exceeds protocol limit")
		}
		p.Eligible = rest[:count]
		var reply clusterReply
		if err := clusterCall(ctx, c, "/poll", p, &reply); err != nil {
			return nil, err
		}
		rest = rest[count:]
		if reply.Task != nil || len(rest) == 0 {
			return reply.Task, nil
		}
	}
}
