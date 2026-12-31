package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/cluster"
)

type clusterLoopSession struct {
	Batch, Run, Checkout string
	PID                  int
	Started              string
}

func (n clusterNode) loopAttempt(id string) string { return filepath.Join(n.dir, "loop-attempts", id) }
func (n clusterNode) loopCheckout(id string) string {
	return filepath.Join(n.home, "cluster-worktrees", id)
}

func syncClusterDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

var launchClusterLoop = func(n clusterNode, id string) error {
	file, err := os.OpenFile(filepath.Join(n.loopAttempt(id), "session.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	cmd := exec.Command(selfExe(), "cluster", "loop", "_start", id)
	cmd.Stdout, cmd.Stderr = file, file
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func (n clusterNode) startClusterLoop(t cluster.Task, available *int64) error {
	j := clusterJournal{Task: t}
	jpath := filepath.Join(n.dir, "assignment.json")
	dir := n.loopAttempt(t.ID)
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return err
	}
	// This persistent directory is never reused, including after coordinator
	// rollback. A crash between the intent and exec holds the assignment.
	if err := os.Mkdir(dir, 0700); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		return writeJobsJSON(jpath, j)
	}
	if err := syncClusterDir(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := writeJobsJSON(filepath.Join(dir, "task.json"), t); err != nil {
		return err
	}
	if err := syncClusterDir(dir); err != nil {
		return err
	}
	if err := writeJobsJSON(jpath, j); err != nil {
		return err
	}
	if err := syncClusterDir(n.dir); err != nil {
		return err
	}
	a, err := n.approval(t.Definition)
	if err != nil || a.Manifest.spec() != t.Spec || available == nil || *available < loopMinFreeGB*1e9 {
		return n.saveLoopOutcome(t, "missed")
	}
	if err := launchClusterLoop(n, t.ID); err != nil {
		if e := n.saveLoopOutcome(t, "failed"); e != nil {
			return e
		}
		return err
	}
	return nil
}

func (n clusterNode) saveLoopOutcome(t cluster.Task, state string) error {
	dir := n.loopAttempt(t.ID)
	if err := writeJobsJSON(filepath.Join(dir, "outcome.json"), clusterOutcome(t, state, "", nil)); err != nil {
		return err
	}
	return syncClusterDir(dir)
}

func (n clusterNode) bootstrapClusterLoop(id string) error {
	dir := n.loopAttempt(id)
	// A delayed or repeated bootstrap cannot race manual reconciliation.
	return withJobsFileLock(filepath.Join(dir, "bootstrap.lock"), func() error {
		var j clusterJournal
		if err := readJobsJSON(filepath.Join(n.dir, "assignment.json"), &j); err != nil {
			return err
		}
		t := j.Task
		if t.ID != id || j.Receipt != nil || !cluster.IsLoop(t.Job) {
			return errClusterUncertain
		}
		var recorded cluster.Task
		if err := readJobsJSON(filepath.Join(dir, "task.json"), &recorded); err != nil || recorded != t {
			return errClusterUncertain
		}
		var old clusterReceipt
		if err := readJobsJSON(filepath.Join(dir, "outcome.json"), &old); err != nil || old.Result.ID != "" {
			return errClusterUncertain
		}
		// O_EXCL remains set across process death and also blocks accidental
		// invocation of this hidden entry point a second time.
		marker, err := os.OpenFile(filepath.Join(dir, "started"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err = marker.Close(); err != nil {
			return err
		}
		if err = syncClusterDir(dir); err != nil {
			return err
		}
		var r *loopRun
		err = withJobsFileLock(filepath.Join(n.dir, "loop-approvals.lock"), func() error {
			a, err := n.approval(t.Definition)
			if err != nil {
				return err
			}
			m := a.Manifest
			if m.spec() != t.Spec {
				return errors.New("approved loop manifest differs")
			}
			if err = m.validate(); err != nil {
				return err
			}
			if err = a.checkRepo(); err != nil {
				return err
			}
			if err = loopAlreadyRunning(a.Repo); err != nil {
				return err
			}
			checkout := n.loopCheckout(id)
			if err = clusterServicePath(checkout); err != nil {
				return err
			}
			if err = os.MkdirAll(filepath.Dir(checkout), 0700); err != nil {
				return err
			}
			if _, err = os.Lstat(checkout); !errors.Is(err, os.ErrNotExist) {
				return errors.New("worker checkout already exists or is inaccessible")
			}
			if msg, err := gitLoop(a.Repo, "worktree", "add", "-b", m.Branch, "--", checkout, m.Base); err != nil {
				return fmt.Errorf("create reserved worktree: %s: %w", termSafeLines(msg), err)
			}
			if err = boundaryAllowsLaunch(&Spec{Run: "loop", Label: "a coordinated loop", Dir: checkout}); err != nil {
				return err
			}
			builders := configBuilders(&m.Config)
			engine, _, _ := strings.Cut(builders[0], ":")
			who := loopSession{Keys: []string{"cluster:" + id}, Engine: engine, PID: os.Getpid(), Started: processStarted(os.Getpid())}
			b, run, err := recordBatch(checkout, who, m.Checks, "claude,codex", m.Briefs, &m.Config)
			if err != nil {
				return err
			}
			session := clusterLoopSession{Batch: b.ID, Run: run.ID, Checkout: checkout, PID: who.PID, Started: who.Started}
			if err = writeJobsJSON(filepath.Join(dir, "session.json"), session); err != nil {
				return err
			}
			if err = syncClusterDir(dir); err != nil {
				return err
			}
			r = run
			return r.set(loopBatchRev, "reviewing the worker-approved briefs", "cluster_started", map[string]any{"task": id, "manifest": t.Definition, "base": m.Base})
		})
		if err != nil {
			if e := n.saveLoopOutcome(t, "failed"); e != nil {
				return e
			}
			return err
		}
		// Reviewers and builders use the normal detached contractor path. The
		// host stays alive through the first review to honor this exact approval
		// even when the polling worker or coordinator disconnects.
		if err = spawnBatchReview(r.ID); err != nil {
			_ = r.set(loopFailed, "could not start batch review", "failed", nil)
			return err
		}
		if err = n.waitClusterReview(t, r); err != nil {
			return err
		}
		// Keep the dedicated process session alive between contractors, including
		// when no tmux server or coordinator is available to wake a timed pause.
		return n.watchClusterBatch(t, r.Batch)
	})
}

func (n clusterNode) waitClusterReview(t cluster.Task, first *loopRun) error {
	for {
		r, err := loadLoopRun(first.ID)
		if err != nil {
			return err
		}
		switch r.State {
		case loopBatchRev:
		case loopPaused:
			resumeClusterPause(r)
		case loopAwaiting:
			if r.HumanApproval || r.Revision != 1 {
				return nil
			}
			return withJobsFileLock(filepath.Join(n.dir, "loop-approvals.lock"), func() error {
				return withRunLock(r.ID, func(cur *loopRun) error {
					if cur.State != loopAwaiting || cur.HumanApproval || cur.Revision != 1 {
						return nil
					}
					return loopApproveRunLocked(cur, 1, func() map[string]any { return map[string]any{"worker_manifest": t.Definition} })
				})
			})
		default:
			return nil
		}
		time.Sleep(time.Second)
	}
}

func (n clusterNode) observeClusterLoop(t cluster.Task) (*clusterReceipt, error) {
	dir := n.loopAttempt(t.ID)
	var saved clusterReceipt
	if err := readJobsJSON(filepath.Join(dir, "outcome.json"), &saved); err != nil {
		return nil, err
	}
	if saved.Result.ID != "" {
		if saved.Result.ID != t.ID || saved.Result.Attempt != t.Attempt {
			return nil, errClusterUncertain
		}
		return &saved, nil
	}
	var session clusterLoopSession
	if err := readJobsJSON(filepath.Join(dir, "session.json"), &session); err != nil {
		return nil, err
	}
	if session.Batch == "" {
		return nil, errClusterUncertain
	}
	b, err := loadBatch(session.Batch)
	if err != nil || len(b.Runs) == 0 || b.Runs[0] != session.Run {
		return nil, errClusterUncertain
	}
	r, err := loadLoopRun(b.Runs[len(b.Runs)-1])
	if err != nil || r.Batch != b.ID || r.Repo != session.Checkout {
		return nil, errClusterUncertain
	}
	if b.Deferral != "" {
		r, err = loadLoopRun(b.Deferral)
		if err != nil || r.Batch != b.ID || r.Repo != session.Checkout {
			return nil, errClusterUncertain
		}
	}
	if r.State == loopFailed || r.State == loopStopped || b.Stopped || b.Failed {
		return nil, errClusterUncertain
	}
	if r.State != loopPRReady || len(b.Ends) != len(b.Briefs) || anyDeferred(b) || clusterLoopContractorActive(b) {
		return nil, nil
	}
	if err = n.saveLoopOutcome(t, "succeeded"); err != nil {
		return nil, err
	}
	return clusterOutcome(t, "succeeded", "", nil), nil
}
func clusterLoopContractorActive(b *loopBatch) bool {
	for _, c := range loadContractors() {
		if (c.State == "starting" || c.State == "running") && (slices.Contains(b.Runs, c.Loop) || b.Deferral != "" && b.Deferral == c.Loop) {
			return true
		}
	}
	return false
}

func (n clusterNode) reconcileLoop(j clusterJournal, path string) error {
	dir := n.loopAttempt(j.Task.ID)
	lock, err := os.OpenFile(filepath.Join(dir, "bootstrap.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("worker loop session is still starting or reviewing")
	}
	var s clusterLoopSession
	if err = readJobsJSON(filepath.Join(dir, "session.json"), &s); err != nil {
		return err
	}
	if s.Batch != "" {
		b, err := loadBatch(s.Batch)
		if err != nil {
			return err
		}
		for _, id := range append(slices.Clone(b.Runs), b.Deferral) {
			if id == "" {
				continue
			}
			r, err := loadLoopRun(id)
			if err != nil {
				return err
			}
			if r.live() {
				return fmt.Errorf("stop local loop %s before reconciliation", r.ID)
			}
		}
		if clusterLoopContractorActive(b) {
			return errors.New("a local contractor is still active")
		}
	}
	if err = n.saveLoopOutcome(j.Task, "stopped"); err != nil {
		return err
	}
	j.Receipt = clusterOutcome(j.Task, "stopped", "", nil)
	return writeJobsJSON(path, j)
}

// A failed or interrupted start can leave a checkout before a loop run exists.
// Its durable assignment protects it from the normal idle-worktree sweeper.
func clusterLoopProtected(path string) bool {
	id := filepath.Base(path)
	if !clusterLoopDigest.MatchString(id) {
		return false
	}
	n, err := localCluster()
	if err != nil || resolvedDir(path) != resolvedDir(n.loopCheckout(id)) {
		return false
	}
	var done clusterReceipt
	if err = readJobsJSON(filepath.Join(n.loopAttempt(id), "outcome.json"), &done); err != nil {
		return true
	}
	return done.Result.ID != id
}

const clusterLoopReviseAdvice = "the assigned manifest is immutable; reconcile this assignment, then approve and queue the corrected manifest on a new branch"

func clusterLoopID(r *loopRun) string {
	if r != nil && len(r.Session) == 1 {
		id, ok := strings.CutPrefix(r.Session[0], "cluster:")
		if ok && clusterLoopDigest.MatchString(id) {
			return id
		}
	}
	return ""
}

// All approval surfaces use this check, including local UI approvals issued
// concurrently with the detached session or after a paused review resumes.
func verifyClusterLoopApproval(id string, r *loopRun) error {
	n, err := localCluster()
	if err != nil {
		return err
	}
	var t cluster.Task
	if err = readJobsJSON(filepath.Join(n.loopAttempt(id), "task.json"), &t); err != nil {
		return err
	}
	if t.ID != id {
		return errClusterUncertain
	}
	a, err := n.approval(t.Definition)
	if err != nil {
		return err
	}
	m := a.Manifest
	b, err := loadBatch(r.Batch)
	if err != nil {
		return err
	}
	if t.Spec != m.spec() || r.Step != 1 || r.Revision != 1 || len(b.Runs) != 1 || b.Runs[0] != r.ID || len(b.Edits) > 0 || resolvedDir(r.Repo) != resolvedDir(n.loopCheckout(id)) || !slices.Equal(m.Briefs, b.Briefs) || !slices.Equal(m.Checks, r.Checks) || configHash(&m.Config) != configHash(b.Config) || configHash(&m.Config) != configHash(r.Config) {
		return errors.New("reviewed loop differs from worker approval")
	}
	head, err := gitLoop(r.Repo, "rev-parse", "HEAD")
	if err != nil || head != m.Base || checkoutBranch(r.Repo) != m.Branch {
		return errors.New("reviewed checkout differs from worker approval")
	}
	status, err := gitLoop(r.Repo, "status", "--porcelain", "--untracked-files=all")
	if err != nil || status != "" {
		return errors.New("reviewed checkout changed before its baseline")
	}
	return nil
}

func resumeClusterPause(r *loopRun) {
	if r.State == loopPaused && !r.PausedUntil.IsZero() && time.Now().After(r.PausedUntil) {
		_ = loopResumeRun(r.ID, "worker observed reviewer limit expiry")
	}
}

func (n clusterNode) watchClusterBatch(t cluster.Task, id string) error {
	for {
		b, err := loadBatch(id)
		if err != nil {
			return err
		}
		if len(b.Runs) == 0 {
			return errClusterUncertain
		}
		last := b.Runs[len(b.Runs)-1]
		if b.Deferral != "" {
			last = b.Deferral
		}
		r, err := loadLoopRun(last)
		if err != nil {
			return err
		}
		if b.Failed || b.Stopped || r.State == loopFailed || r.State == loopStopped {
			return nil
		}
		if r.State == loopPRReady && len(b.Ends) == len(b.Briefs) && !anyDeferred(b) {
			receipt, err := n.observeClusterLoop(t)
			if err != nil || receipt != nil {
				return err
			}
		}
		resumeClusterPause(r)
		time.Sleep(time.Second)
	}
}
