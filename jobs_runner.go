package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/gitwt"
	"partyline.sh/partyline/internal/jobs"
)

// localJobsRunner has no process ownership: all durable state belongs to the
// store and the detached supervisor. The command seam is evaluated before exec
// and serialized, so tests and future engine adapters use the same supervisor.
type localJobsRunner struct {
	coordinatorLocal     bool
	clusterImage         string // worker-local immutable Linux image for coordinated Codex jobs
	home                 string
	store                jobs.Store
	approvals            jobs.Approvals
	supervisorExecutable string
	engineCommand        func(jobs.Definition) (*exec.Cmd, error)
	// runLimit is used by integration tests without waiting a full minute.
	runLimit time.Duration
	// resultGrace is how long an engine may keep running after its result (default
	// jobsResultGrace); tests shorten it.
	resultGrace  time.Duration
	notifyPoster jobsSlackPoster
	notifyBot    jobsSlackBotPoster
	notifyWait   func(context.Context) error // test seam for inter-message pacing
}

var _ jobs.Runner = (*localJobsRunner)(nil)

func newLocalJobsRunner(home string, store jobs.Store) *localJobsRunner {
	r := &localJobsRunner{home: home, store: store, approvals: &fileJobsApprovals{path: filepath.Join(home, ".partyline", "jobs", "approved.json")}}
	if runtime.GOOS == "linux" && os.Getenv("PARTYLINE_SERVICE_ROOT") == home {
		r.clusterImage = r.localNode().localScheduleImage()
		r.coordinatorLocal = r.clusterImage != ""
	}
	return r
}
func (r *localJobsRunner) base() string { return filepath.Join(r.home, ".partyline", "jobs") }
func (r *localJobsRunner) command(d jobs.Definition, paths ...string) (*exec.Cmd, error) {
	if r.engineCommand != nil {
		return r.engineCommand(d)
	}
	if r.containerJob(d) {
		cmd, err := jobsEngineArgs(d, paths...)
		if err != nil {
			return nil, err
		}
		docker, err := dockerBinary()
		if err != nil {
			return nil, err
		}
		cmd.Path = docker
		cmd.Err = nil
		return cmd, nil
	}
	return jobsEngineCommand(d, paths...)
}
func (r *localJobsRunner) Check(d jobs.Definition) error {
	if len(d.Job.Notify) > 0 && d.Has(jobs.CapFull) {
		return errors.New("notify with full is refused: unsandboxed jobs could read the Slack webhook")
	}

	if d.Coordination.Mode == jobs.ModeCoordinated {
		if err := clusterJobPolicy(d); err != nil {
			return err
		}
	}
	if (d.Coordination.Mode != jobs.ModeLocalOnly && d.Coordination.Mode != jobs.ModeCoordinated) || (d.Job.Engine != "codex" && d.Job.Engine != "claude") {
		return jobs.ErrUnsupported
	}
	if r.coordinatorLocal && d.Coordination.Mode == jobs.ModeLocalOnly {
		return r.checkCoordinatorJob(d)
	}
	if r.clusterImage != "" && d.Coordination.Mode == jobs.ModeCoordinated {
		return clusterCheckLinuxEngine(r.base(), r.clusterImage, d)
	}
	if r.engineCommand == nil {
		if err := jobsEngineSupported(d); err != nil {
			return err
		}
	}
	cmd, err := r.command(d)
	if err == nil {
		err = cmd.Err
	}
	if err == nil && r.engineCommand == nil {
		err = jobsCheckEngineCLI(d.Job.Engine, cmd.Path)
	}
	return err
}
func jobsRandomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func (r *localJobsRunner) repo(d jobs.Definition) (string, error) {
	var repos []string
	if strings.HasPrefix(d.RepoID, "local:") {
		repos = append(repos, strings.TrimPrefix(d.RepoID, "local:"))
	} else if err := readJobsJSON(filepath.Join(r.base(), "repos.json"), &repos); err != nil {
		return "", err
	}
	for _, repo := range repos {
		root, err := jobsRepoRoot(repo)
		if err != nil {
			continue
		}
		id, err := jobsRepoID(root)
		if err == nil && id == d.RepoID {
			return root, nil
		}
	}
	return "", fmt.Errorf("no registered checkout for %s", d.RepoID)
}

type jobsLaunch struct {
	CoordinatorLocal bool      `json:"coordinator_local,omitempty"`
	ClusterImage     string    `json:"cluster_image,omitempty"`
	Browser          string    `json:"browser,omitempty"`
	BrowserSeccomp   string    `json:"browser_seccomp,omitempty"`
	Engine           string    `json:"engine"`
	State            bool      `json:"state,omitempty"`
	Repo             string    `json:"repo"`
	Head             string    `json:"head"`
	Worktree         string    `json:"worktree"`
	Token            string    `json:"token"`
	Path             string    `json:"path"`
	Args             []string  `json:"args"`
	Env              []string  `json:"env"`
	Deadline         time.Time `json:"deadline"`
	// ResultGrace is how long the engine may keep running after it wrote a valid result; zero is
	// jobsResultGrace.
	ResultGrace time.Duration `json:"result_grace,omitempty"`
}

// jobsResultGrace is how long an engine may keep running after `ptln jobs done`: long enough to
// print its last message and exit, short enough that a hung engine does not run to its limit.
const jobsResultGrace = 60 * time.Second

type jobsSupervisor struct {
	PID        int       `json:"pid"`
	EnginePID  int       `json:"engine_pid"`
	EnginePGID int       `json:"engine_pgid"`
	Deadline   time.Time `json:"deadline"`
}

// jobsSupervisorLock is held exclusively by a run's supervisor for its whole life (opened
// close-on-exec, so nothing it starts inherits it).
func jobsSupervisorLock(runDir string) string { return filepath.Join(runDir, "supervisor.lock") }

// jobsSupervisorAlive reports whether this run's supervisor is still alive: its lock is held. A PID
// alone can be reused by an unrelated process, which cannot hold this lock, so a recorded PID is
// trusted (and signalled) only while the lock is held. No process inspection is needed, which also
// keeps this working inside sandboxes that deny reading other processes.
func jobsSupervisorAlive(runDir string, meta jobsSupervisor) bool {
	if meta.PID <= 0 {
		return false
	}
	f, err := os.OpenFile(jobsSupervisorLock(runDir), os.O_RDWR, 0)
	if err != nil {
		return false // never created: no supervisor ever owned this run
	}
	defer f.Close()
	// A shared probe: probes never block each other (so two overlapping probes of a dead supervisor
	// both see "gone"), while the supervisor's exclusive lock blocks every probe.
	if err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		return errors.Is(err, unix.EWOULDBLOCK)
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return false
}

func jobsAlive(pid int) bool {
	return pid > 0 && (unix.Kill(pid, 0) == nil || unix.Kill(pid, 0) == unix.EPERM)
}
func (r *localJobsRunner) Start(ctx context.Context, d jobs.Definition, o jobs.StartOptions) (run jobs.Run, err error) {
	if d.Coordination.Mode != jobs.ModeLocalOnly {
		return run, jobs.ErrUnsupported
	}
	return r.startPinned(ctx, d, o, nil)
}

// startPinned uses the commit and run ID from the worker journal for a claimed slot.
func (r *localJobsRunner) startPinned(ctx context.Context, d jobs.Definition, o jobs.StartOptions, assignment *clusterStart) (run jobs.Run, err error) {
	var pin, runID, expectedRepo string
	if assignment != nil {
		pin, runID, expectedRepo = assignment.Head, assignment.RunID, assignment.Repo
	}
	if d.Coordination.Mode == jobs.ModeCoordinated && (pin == "" || runID == "" || assignment.TaskID == "") {
		return run, jobs.ErrUnsupported
	}
	if err = ctx.Err(); err != nil {
		return
	}
	if r.approvals == nil || !r.approvals.Approved(d) {
		return run, jobs.ErrNotApproved
	}
	if err = r.Check(d); err != nil {
		return
	}
	repo, err := r.repo(d)
	if err != nil {
		return run, err
	}
	if expectedRepo != "" && repo != expectedRepo {
		return run, jobs.ErrNotApproved
	}
	if (assignment != nil || r.coordinatorLocal) && os.Getenv("PARTYLINE_SERVICE_ROOT") != "" {
		gitDir, err := gitLoop(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return run, err
		}
		for _, path := range []string{repo, gitDir, r.base(), r.store.Root} {
			if err := clusterServicePath(path); err != nil {
				return run, err
			}
		}
	}
	if err = boundaryAllowsLaunch(&Spec{Run: "job", Label: "job " + d.ID(), Dir: repo}); err != nil {
		return run, err
	}
	if err = codexJobRefused(d.Job.Engine, d.ID()); err != nil {
		return run, err
	}
	prompt, err := jobsPrompt(repo, d.Job.Prompt)
	if err != nil {
		return run, err
	}
	sum := sha256.Sum256(prompt)
	if hex.EncodeToString(sum[:]) != d.PromptSHA256 {
		return run, jobs.ErrNotApproved
	}
	// Store.Dir supplies the same stable, hashed job key used for the lock name.
	key := filepath.Base(filepath.Dir(r.store.Dir(d.ID(), "unused")))
	lockPath := filepath.Join(r.base(), "locks", key+".lock")
	if err = os.MkdirAll(filepath.Dir(lockPath), 0700); err != nil {
		return run, err
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return run, err
	}
	defer lock.Close()
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		// The supervisor publishes a run's terminal state before it finishes cleanup and exits
		// (which releases this lock). If every recorded run is already terminal, the holder is a
		// supervisor that is closing up: wait briefly for it rather than reporting busy.
		if !r.jobsOnlyFinishing(d.ID()) {
			return run, jobs.ErrBusy
		}
		if err = jobsWaitLock(ctx, lock, 3*time.Second); err != nil {
			return run, err
		}
	}
	history, err := r.List(d.ID())
	if err != nil {
		return run, err
	}
	r.pruneWorktrees(history)
	for _, old := range history {
		if old.HoldsLock() {
			return run, jobs.ErrBusy
		}
	}
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		return run, err
	}
	if pin != "" && strings.TrimSpace(string(head)) != pin {
		return run, jobs.ErrNotApproved
	}
	var browserCheck []byte
	if d.Job.Browser == "required" {
		browserCheck, err = jobsPinnedBrowserScript(repo, pin, d)
		if err != nil {
			return run, err
		}
	}
	now := time.Now()
	limit := time.Duration(d.Job.Limit.Minutes) * time.Minute
	if limit <= 0 {
		limit = jobs.DefaultMinutes * time.Minute
	}
	if r.runLimit > 0 {
		limit = r.runLimit
	}
	slot := o.Slot
	if slot == "" {
		slot = "manual"
	}
	machine, _ := os.Hostname()
	if runID == "" {
		runID = jobsRandomID()
	}
	run = jobs.Run{ID: runID, JobID: d.ID(), DefinitionHash: d.Hash(), Machine: machine, Slot: slot, State: jobs.Queued, Started: now}
	if d.Coordination.Mode == jobs.ModeCoordinated {
		run.ClusterTask = assignment.TaskID
		run.BrowserRequired = d.Job.Browser == "required"
	}
	if len(d.Job.Notify) > 0 {
		run.Notify = &jobs.Delivery{Status: "pending", Slack: d.Job.Slack, Engine: strings.TrimSuffix(d.Job.Engine+" "+d.Job.Model, " "), Updated: now}
	}
	if err = r.store.Prepare(&run); err != nil {
		return
	}
	dir := r.store.Dir(run.JobID, run.ID)
	cmd, err := r.command(d, run.ResultDir, filepath.Join(r.base(), "worktrees", run.ID), repo)
	if err != nil {
		return run, err
	}
	if err = writeJobsAtomic(filepath.Join(dir, "prompt.md"), prompt); err != nil {
		return
	}
	launch := jobsLaunch{Engine: d.Job.Engine, State: d.Job.State, Repo: repo, Head: strings.TrimSpace(string(head)), Worktree: filepath.Join(r.base(), "worktrees", run.ID), Token: jobsRandomID(), Path: cmd.Path, Args: cmd.Args, Env: cmd.Env, Deadline: now.Add(limit), ResultGrace: r.resultGrace}
	if r.containerJob(d) {
		launch.CoordinatorLocal = r.coordinatorLocal && d.Coordination.Mode == jobs.ModeLocalOnly
		launch.ClusterImage = r.clusterImage
	}
	if run.BrowserRequired {
		if launch.ClusterImage == "" {
			launch.Browser = jobsHostBrowser()
			if launch.Browser == "" {
				return run, errors.New("configured browser runtime is unavailable")
			}
		} else {
			launch.BrowserSeccomp = filepath.Join(r.home, ".partyline", "cluster", clusterBrowserSeccompFile)
		}
		if err = writeJobsAtomic(filepath.Join(dir, "browser-check.sh"), browserCheck); err != nil {
			return
		}
	}
	if err = writeJobsJSON(filepath.Join(dir, "launch.json"), launch); err != nil {
		return
	}
	recordLock, err := os.OpenFile(filepath.Join(dir, "record.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return run, err
	}
	defer recordLock.Close()
	if err = unix.Flock(int(recordLock.Fd()), unix.LOCK_EX); err != nil {
		return run, err
	}
	if err = r.store.Save(run); err != nil {
		return
	}
	defer func() {
		if err != nil {
			run.State, run.Reason, run.Ended = jobs.Failed, err.Error(), time.Now()
			if r.store.Save(run) == nil && run.Notify != nil && run.ClusterTask == "" {
				// If the supervisor could not take ownership, finish delivery here,
				// outside the engine, after saving the final state.
				_ = unix.Flock(int(recordLock.Fd()), unix.LOCK_UN)
				_ = r.deliverNotification(context.Background(), run.ID, false)
				if saved, e := r.store.Get(run.JobID, run.ID); e == nil {
					run = saved
				}
			}
		}
	}()
	exe := r.supervisorExecutable
	if exe == "" {
		exe, err = os.Executable()
		if err != nil {
			return
		}
	}
	supervisor := exec.Command(exe, "_jobs-supervise", run.ID)
	supervisor.Env = append(os.Environ(), "PTLN_JOBS_HOME="+r.home, "PTLN_JOBS_STORE="+r.store.Root)
	supervisor.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	supervisor.ExtraFiles = []*os.File{lock}
	// A pipe handshake ensures the pid is durable before the supervisor can run.
	ready, release, err := os.Pipe()
	if err != nil {
		return run, err
	}
	defer ready.Close()
	defer release.Close()
	ack, ackWriter, err := os.Pipe()
	if err != nil {
		return run, err
	}
	defer ack.Close()
	defer ackWriter.Close()
	supervisor.ExtraFiles = append(supervisor.ExtraFiles, ready, ackWriter)
	if err = supervisor.Start(); err != nil {
		run.State, run.Reason, run.Ended = jobs.Failed, err.Error(), time.Now()
		_ = r.store.Save(run)
		return run, err
	}
	ready.Close()
	ackWriter.Close()
	go supervisor.Wait() // reap when the starter remains alive; ownership is still detached
	meta := jobsSupervisor{PID: supervisor.Process.Pid, Deadline: launch.Deadline}
	if err = writeJobsJSON(filepath.Join(dir, "supervisor.json"), meta); err != nil {
		_ = supervisor.Process.Kill()
		return run, err
	}
	_, err = release.Write([]byte{1})
	if err != nil {
		_ = supervisor.Process.Kill()
		return run, err
	}
	// Start may return only after SIGTERM has a supervisor handler.
	_ = ack.SetReadDeadline(time.Now().Add(5 * time.Second))
	var acknowledged [1]byte
	if _, err = io.ReadFull(ack, acknowledged[:]); err != nil {
		_ = supervisor.Process.Kill()
	}
	return run, err
}

func (r *localJobsRunner) rawList(jobID string) ([]jobs.Run, error) {
	if jobID != "" {
		return r.store.List(jobID)
	}
	entries, err := os.ReadDir(r.store.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []jobs.Run
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		paths, err := filepath.Glob(filepath.Join(r.store.Root, entry.Name(), "*", "run.json"))
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			var run jobs.Run
			if err := readJobsJSON(path, &run); err == nil && run.ID != "" {
				run.RecoverDelivery()
				out = append(out, run)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out, nil
}
func (r *localJobsRunner) lookup(id string) (jobs.Run, error) {
	runs, err := r.rawList("")
	if err != nil {
		return jobs.Run{}, err
	}
	for _, run := range runs {
		if run.ID == id {
			return run, nil
		}
	}
	return jobs.Run{}, jobs.ErrNoRun
}
func (r *localJobsRunner) update(id string, fn func(*jobs.Run) error) (jobs.Run, error) {
	run, err := r.lookup(id)
	if err != nil {
		return run, err
	}
	return r.updateForJob(run.JobID, id, fn)
}
func (r *localJobsRunner) updateForJob(jobID, id string, fn func(*jobs.Run) error) (run jobs.Run, err error) {
	err = withJobsFileLock(filepath.Join(r.store.Dir(jobID, id), "record.lock"), func() error {
		var e error
		run, e = r.store.Get(jobID, id)
		if e != nil {
			return e
		}
		if e = fn(&run); e != nil {
			return e
		}
		return r.store.Save(run)
	})
	return run, err
}
func (r *localJobsRunner) Get(id string) (jobs.Run, error) {
	run, err := r.lookup(id)
	if err != nil {
		return run, err
	}
	return r.getForJob(run.JobID, id)
}
func (r *localJobsRunner) getForJob(jobID, id string) (jobs.Run, error) {
	return r.refreshForJob(jobID, id, true)
}

// List pages recover supervisor state without reading results or copying artifacts.
func (r *localJobsRunner) refreshForJob(jobID, id string, readResult bool) (jobs.Run, error) {
	return r.updateForJob(jobID, id, func(run *jobs.Run) error {
		dir := r.store.Dir(run.JobID, id)
		var meta jobsSupervisor
		if err := readJobsJSON(filepath.Join(dir, "supervisor.json"), &meta); err != nil {
			return err
		}
		if (run.State == jobs.Running || run.State == jobs.Queued) && !jobsSupervisorAlive(dir, meta) {
			run.State, run.Reason, run.Ended = jobs.Unknown, "supervisor is gone", time.Now()
			run.ClosePhase(run.Ended)
		}
		if run.State.Terminal() && !jobsSupervisorAlive(dir, meta) {
			run.ClosePhase(run.Ended)
		}
		if run.Notify != nil && run.Notify.Status == "pending" && (run.State == jobs.Unknown || run.State == jobs.Stopped || run.State == jobs.Missed) {
			run.Notify.Status, run.Notify.Updated = "skipped", time.Now()
		}
		// Late results may supply evidence but never change terminal state or lock ownership.
		if readResult && run.State.Terminal() && run.Result == nil {
			var launch jobsLaunch
			if readJobsJSON(filepath.Join(dir, "launch.json"), &launch) == nil {
				if res, err := readJobsRunResult(*run, launch.Token); err == nil {
					if err := copyJobsArtifacts(launch.Worktree, dir, &res); err == nil {
						run.Result = &res
					}
				}
			}
		}
		return nil
	})
}

// snapshotForJob is the live view's read: no record lock (the supervisor holds it across
// Slack delivery) and no write. A run whose supervisor is gone is shown as unknown, as
// refreshForJob would record it; the next locked read persists that.
func (r *localJobsRunner) snapshotForJob(jobID, id string) (jobs.Run, error) {
	run, err := r.store.Peek(jobID, id)
	if err != nil {
		return run, err
	}
	if !run.State.Terminal() {
		dir := r.store.Dir(jobID, id)
		var meta jobsSupervisor
		if err := readJobsJSON(filepath.Join(dir, "supervisor.json"), &meta); err != nil {
			return run, err
		}
		if !jobsSupervisorAlive(dir, meta) {
			// The supervisor may have published its final record just before exiting.
			if again, err := r.store.Peek(jobID, id); err == nil && again.State.Terminal() {
				run = again
			} else {
				run.State, run.Reason, run.Ended = jobs.Unknown, "supervisor is gone", time.Now()
				run.ClosePhase(run.Ended)
			}
		}
	}
	// refreshForJob's rule, in memory only: these states never deliver a pending result.
	if run.Notify != nil && run.Notify.Status == "pending" && (run.State == jobs.Unknown || run.State == jobs.Stopped || run.State == jobs.Missed) {
		run.Notify.Status = "skipped"
	}
	return run, nil
}
func (r *localJobsRunner) List(jobID string) ([]jobs.Run, error) {
	runs, err := r.rawList(jobID)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		if runs[i].State == jobs.Missed {
			continue
		}
		runs[i], err = r.getForJob(runs[i].JobID, runs[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return runs, nil
}
func (r *localJobsRunner) Stop(ctx context.Context, id string) (jobs.Run, error) {
	run, err := r.Get(id)
	if err != nil || run.State.Terminal() {
		return run, err
	}
	var meta jobsSupervisor
	if err = readJobsJSON(filepath.Join(r.store.Dir(run.JobID, id), "supervisor.json"), &meta); err != nil {
		return run, err
	}
	if !jobsSupervisorAlive(r.store.Dir(run.JobID, id), meta) || unix.Kill(meta.PID, unix.SIGTERM) != nil {
		return r.update(id, func(run *jobs.Run) error {
			if !run.State.Terminal() {
				run.State, run.Reason, run.Ended = jobs.Unknown, "supervisor is gone", time.Now()
				run.ClosePhase(run.Ended)
			}
			return nil
		})
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-ticker.C:
			run, err = r.Get(id)
			if err != nil || run.State.Terminal() {
				return run, err
			}
		}
	}
}
func (r *localJobsRunner) Accept(id string) (jobs.Run, error) {
	return r.update(id, func(run *jobs.Run) error {
		if !run.State.Terminal() {
			return fmt.Errorf("run is still %s; stop it first", run.State)
		}
		run.Accepted = true
		return nil
	})
}

func readJobsRunResult(run jobs.Run, token string) (jobs.Result, error) {
	f, err := os.OpenFile(filepath.Join(run.ResultDir, "result.json"), os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return jobs.Result{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return jobs.Result{}, err
	}
	if !info.Mode().IsRegular() {
		return jobs.Result{}, errors.New("result must be a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil {
		return jobs.Result{}, err
	}
	if len(b) > 1024*1024 {
		return jobs.Result{}, errors.New("result is too large")
	}
	var res jobs.Result
	if err = json.Unmarshal(b, &res); err != nil {
		return res, err
	}
	return res, res.Validate(token)
}

const jobsArtifactLimit = 32 * 1024 * 1024

func copyJobsArtifacts(worktree, dir string, res *jobs.Result) error {
	if len(res.Artifacts) == 0 {
		return nil
	}
	if len(res.Artifacts) > 128 {
		return errors.New("result exceeds 128 artifacts")
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return err
	}
	defer root.Close()
	staging, err := os.MkdirTemp(dir, ".artifacts-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	var paths []string
	remaining := int64(jobsArtifactLimit)
	for i, path := range res.Artifacts {
		if !filepath.IsLocal(path) {
			return fmt.Errorf("artifact escapes worktree: %s", path)
		}
		// Root.Open enforces confinement even across concurrent symlink replacements.
		f, err := root.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return err
		}
		if !info.Mode().IsRegular() {
			f.Close()
			return fmt.Errorf("artifact must be a regular file: %s", path)
		}
		name := fmt.Sprintf("%03d-%s", i, filepath.Base(path))
		dst, err := os.OpenFile(filepath.Join(staging, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			f.Close()
			return err
		}
		n, copyErr := io.Copy(dst, io.LimitReader(f, remaining+1))
		f.Close()
		closeErr := dst.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		remaining -= n
		if remaining < 0 {
			return errors.New("artifacts exceed 32 MiB")
		}
		paths = append(paths, filepath.Join(dir, "artifacts", name))
	}
	if err := os.Rename(staging, filepath.Join(dir, "artifacts")); err != nil {
		return err
	}
	res.Artifacts = paths
	return nil
}

// jobsSuperviseMain is also invoked by the test binary's init, before HOME is changed.
func jobsSuperviseMain(id string) error {
	home, storeRoot := os.Getenv("PTLN_JOBS_HOME"), os.Getenv("PTLN_JOBS_STORE")
	if home == "" || storeRoot == "" {
		return errors.New("missing supervisor store")
	}
	r := newLocalJobsRunner(home, jobs.Store{Root: storeRoot})
	run, err := r.lookup(id)
	if err != nil {
		return err
	}
	dir := r.store.Dir(run.JobID, id)
	var launch jobsLaunch
	if err := readJobsJSON(filepath.Join(dir, "launch.json"), &launch); err != nil {
		return err
	}
	// Register before setup so Stop works during worktree creation too.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, unix.SIGTERM, unix.SIGINT)
	defer signal.Stop(stop)
	// Take this run's supervisor lock before acknowledging the starter, so from the moment Start
	// returns, "alive" means this process holds it (see jobsSupervisorAlive). Go opens it
	// close-on-exec; it is released only when this process exits.
	supLock, err := os.OpenFile(jobsSupervisorLock(dir), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer supLock.Close()
	if err := unix.Flock(int(supLock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return fmt.Errorf("another supervisor owns run %s: %w", id, err)
	}
	ack := os.NewFile(5, "supervisor-ready")
	if ack == nil {
		return errors.New("missing supervisor acknowledgment")
	}
	if _, err := ack.Write([]byte{1}); err != nil {
		ack.Close()
		return err
	}
	ack.Close()
	// Descriptors 3-5 come from the starter through ExtraFiles, which Go does not mark close-on-exec
	// in the child. Without this the job lock (fd 3) leaks into git and the engine, and a background
	// child of a finished run keeps the job locked.
	for fd := 3; fd <= 5; fd++ {
		syscall.CloseOnExec(fd)
	}
	lock := os.NewFile(3, "job-lock")
	if lock == nil {
		return errors.New("missing job lock")
	}
	defer lock.Close()
	ready := os.NewFile(4, "starter-ready")
	if ready == nil {
		return errors.New("missing starter handshake")
	}
	var b [1]byte
	_, err = io.ReadFull(ready, b[:])
	ready.Close()
	if err != nil {
		return err
	}
	meta := jobsSupervisor{PID: os.Getpid(), Deadline: launch.Deadline}
	// The limit is counted on this process's monotonic clock, which on macOS stops while the Mac
	// sleeps, as the engine does. launch.Deadline is wall-clock time and carries no monotonic
	// reading, so comparing against it directly would call a run that slept through its deadline
	// timed out the moment it finished, even though it worked for less than its limit (seen: a
	// 20-minute job started at 08:00, the Mac slept until 09:11, the job finished at 09:19).
	budgetEnd := time.Now().Add(time.Until(launch.Deadline))
	resultGrace := launch.ResultGrace
	if resultGrace <= 0 {
		resultGrace = jobsResultGrace
	}
	_, err = r.update(id, func(run *jobs.Run) error {
		run.State = jobs.Running
		run.StartPhase("worktree", "", time.Now())
		return nil
	})
	if err != nil {
		return err
	}
	log, err := os.OpenFile(run.LogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	activity := &jobsActivityWriter{log: log, dir: dir}
	activity.engine = launch.Engine
	activity.secrets = []string{launch.Token}
	_ = os.WriteFile(filepath.Join(dir, "activity.jsonl"), nil, 0600)
	_ = writeJobsJSON(filepath.Join(dir, "activity-summary.json"), activity.summary)
	state, reason := jobs.Failed, "no result"
	engineExited := false
	var engineErr error
	var leftovers []jobs.Process
	stopVerified, inspected := false, false
	scanned := false // leftovers/stopVerified already worked out
	stopGroup := 0   // the process group last started (worktree setup, then the engine)
	codexLoginChanged := false
	var browserVerified bool
	var browserErr error
	defer func() {
		activity.flush()
		if (state == jobs.Stopped || state == jobs.TimedOut) && !scanned {
			tracker := jobsProcessTracker{log: log}
			leftovers, inspected = tracker.settle(launch.Worktree, stopGroup, time.Second)
			stopVerified = inspected && len(leftovers) == 0
		}
		if engineExited {
			_, _ = r.update(id, func(run *jobs.Run) error { run.StartPhase("validate", "", time.Now()); return nil })
		}
		var outcome jobs.Run
		_, saveErr := r.update(id, func(run *jobs.Run) error {
			previousState, previousEnded := run.State, run.Ended
			active := !run.State.Terminal()

			if active {
				if state == jobs.Stopped || state == jobs.TimedOut {
					// Verified only when the process table was read and nothing of the run remains:
					// no sampled descendant (same PID and start time), no member of its process
					// group and nothing working in its worktree. Only then is the lock released.
					run.StopVerified = stopVerified
					run.Leftover = leftovers
				}
				run.State, run.Reason, run.Ended = state, reason, time.Now()
			}
			if res, e := readJobsRunResult(*run, launch.Token); e == nil {
				if e = copyJobsArtifacts(launch.Worktree, dir, &res); e == nil {
					run.Result = &res
					if active && engineExited && run.State == jobs.Failed {
						if engineErr != nil {
							// A success file never hides a failed process.
							run.Reason = jobsEngineExitReason(engineErr)
						} else {
							run.State, run.Reason = res.Status, ""
						}
					}
				} else if run.State == jobs.Failed {
					run.Reason = "invalid artifacts: " + e.Error()
				}
			}
			// The engine's own exit is always part of a failed run's reason, result or not.
			if active && engineExited && engineErr != nil && run.State == jobs.Failed {
				exit := jobsEngineExitReason(engineErr)
				if run.Reason == "" || run.Reason == exit {
					run.Reason = exit
				} else if !strings.Contains(run.Reason, exit) {
					run.Reason = exit + "; " + run.Reason
				}
			}
			if active && browserErr != nil && (run.State == jobs.Succeeded || run.State == jobs.Failed) {
				run.State, run.Reason = jobs.Failed, "browser verification: "+browserErr.Error()
			}
			run.BrowserVerified = browserVerified
			if codexLoginChanged {
				if run.Reason != "" {
					run.Reason += "; "
				}
				run.Reason += jobsCodexLoginChangedNote
			}
			if launch.State {
				if e := os.RemoveAll(filepath.Join(launch.Worktree, ".job-state")); e != nil {
					fmt.Fprintln(log, "remove job state:", e)
				}
			}
			outcome = *run
			run.State, run.Ended = previousState, previousEnded
			return nil
		})
		if saveErr != nil {
			if launch.State {
				if e := os.RemoveAll(filepath.Join(launch.Worktree, ".job-state")); e != nil {
					fmt.Fprintln(log, "remove job state:", e)
				}
			}
			fmt.Fprintln(log, saveErr)
			return
		}
		// Validation needs a terminal result for delivery and state eligibility.
		// Keep the phase live while each supervisor-owned operation runs.
		phase := func(name, note string) {
			_, _ = r.update(id, func(run *jobs.Run) error { run.StartPhase(name, note, time.Now()); return nil })
		}
		// Promote state before delivery: once Slack has a result, the job's dedup state
		// already records it, so a crash after the POST cannot make the next run repeat it.
		if engineExited {
			note := ""
			if !launch.State {
				note = "skipped"
			}
			phase("memory", note)
		}
		if launch.State {
			stateNote := r.applyState(outcome, log)
			if launch.CoordinatorLocal && strings.HasPrefix(stateNote, "rejected:") && outcome.State == jobs.Succeeded {
				// Never publish a successful briefing when its deduplication ledger was rejected.
				outcome.State = jobs.Failed
				outcome.Reason = "job state " + stateNote
				outcome.Result = nil
			}
			fmt.Fprintln(log, "state: "+stateNote)
			_, _ = r.update(id, func(run *jobs.Run) error { run.StateNote = stateNote; return nil })
		}
		if engineExited {
			current, _ := r.store.Get(run.JobID, id)
			note := ""
			if current.Notify == nil {
				note = "skipped"
			}
			phase("deliver", note)
		}
		if run.ClusterTask == "" {
			_ = r.deliverNotificationOutcome(context.Background(), id, false, &outcome)
		}
		_, _ = r.update(id, func(run *jobs.Run) error {
			run.State, run.Reason, run.Result = outcome.State, outcome.Reason, outcome.Result
			run.Ended = time.Now()
			run.ClosePhase(run.Ended)
			return nil
		})
		final, e := r.store.Get(run.JobID, id)
		if e == nil && final.HoldsLock() {
			jobsAlertBlocked(final, launch.Repo, inspected)
		}
		if e == nil && final.State == jobs.Succeeded {
			if out, e := exec.Command("git", "-C", launch.Repo, "worktree", "remove", "--force", launch.Worktree).CombinedOutput(); e != nil {
				fmt.Fprintf(log, "remove worktree: %v: %s\n", e, out)
			}
		}
		// Failed/uncertain worktrees are retained; subsequent starts prune those older than seven days.
	}()
	if err := os.MkdirAll(filepath.Dir(launch.Worktree), 0700); err != nil {
		reason = err.Error()
		return nil
	}
	setupCtx, cancelSetup := context.WithDeadline(context.Background(), budgetEnd)
	defer cancelSetup()
	// Where the file system can clone, the run's files are cloned from the repository's checkout
	// and then checked by git (internal/gitwt/clone.go); a nil plan is git's own checkout. The
	// ignored dependency folders are not brought: a run starts from its commit and nothing else.
	addArgs := []string{"-C", launch.Repo, "worktree", "add", "--detach"}
	clonePlan, _ := gitwt.PlanClone(launch.Repo, filepath.Dir(launch.Worktree), launch.Head)
	if clonePlan != nil {
		addArgs = append(addArgs, "--no-checkout")
	}
	setup := exec.CommandContext(setupCtx, "git", append(addArgs, launch.Worktree, launch.Head)...)
	setup.Stdout, setup.Stderr = log, log
	setup.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := setup.Start(); err != nil {
		if setupCtx.Err() != nil {
			state, reason = jobs.TimedOut, "deadline exceeded"
		} else {
			reason = "create worktree: " + err.Error()
		}
		return nil
	}
	stopGroup = setup.Process.Pid
	setupDone := make(chan error, 1)
	go func() { setupDone <- setup.Wait() }()
	select {
	case <-stop:
		cancelSetup()
		jobsStopProcessGroup(setup.Process.Pid, setupDone, false, log)
		state, reason = jobs.Stopped, "stopped"
		return nil
	case err := <-setupDone:
		if setupCtx.Err() != nil {
			jobsStopProcessGroup(setup.Process.Pid, setupDone, true, log)
			state, reason = jobs.TimedOut, "deadline exceeded"
			return nil
		}
		if err != nil {
			reason = "create worktree: " + err.Error()
			return nil
		}
	}
	if clonePlan != nil {
		populated := make(chan error, 1)
		go func() {
			_, err := clonePlan.Populate(setupCtx, launch.Worktree, gitwt.Options{})
			populated <- err
		}()
		select {
		case <-stop:
			cancelSetup()
			<-populated
			state, reason = jobs.Stopped, "stopped"
			return nil
		case err := <-populated:
			if setupCtx.Err() != nil {
				state, reason = jobs.TimedOut, "deadline exceeded"
				return nil
			}
			if err != nil {
				reason = "create worktree: " + err.Error()
				return nil
			}
		}
	}
	prompt, err := os.ReadFile(filepath.Join(dir, "prompt.md"))
	if err != nil {
		reason = err.Error()
		return nil
	}
	if launch.State {
		if err := r.prepareState(run.JobID, launch.Worktree, log); err != nil {
			reason = "job state: " + err.Error()
			return nil
		}
	}
	contract := "Write result.json in PTLN_JOB_RESULT_DIR with token PTLN_JOB_TOKEN, status (succeeded or failed), summary, and optional artifacts (relative file paths inside this worktree).\n\n"
	if launch.State {
		contract += "Read previous state in $PTLN_JOB_STATE_IN/agent and person-owned feedback in $PTLN_JOB_STATE_IN/human. Write the complete replacement for agent state in $PTLN_JOB_STATE_OUT (not an agent wrapper). Omit output to keep state unchanged. Only regular files, at most 2 levels deep, 50 files and 2 MiB; UTF-8 names without ..; no symlinks. The top-level name human is reserved.\n\n"
	}
	// The supervisor already inherited the starter's environment; avoid writing
	// that entire environment (including credentials) into launch.json.
	engineEnv := launch.Env
	if engineEnv == nil {
		engineEnv = os.Environ()
	}
	// The agent finishes with `ptln jobs done`. The `ptln` on its PATH must be this runner's own
	// build: an older installed ptln has no `jobs` command (seen in the first real run).
	if bin, err := jobsRunPtlnBin(dir); err == nil {
		engineEnv = prependPath(engineEnv, bin)
	} else {
		fmt.Fprintf(log, "ptln for the agent: %v (the agent may reach an older installed ptln)\n", err)
	}
	// Asked again by the supervisor: the boundary may have been declared since the run was started.
	if err := boundaryAllowsLaunch(&Spec{Run: "job", Label: "job " + run.JobID, Dir: launch.Repo}); err != nil {
		reason = err.Error()
		return nil
	}
	if err := codexJobRefused(launch.Engine, run.JobID); err != nil { // a boundary declared since it was started
		reason = err.Error()
		return nil
	}
	cmd := &exec.Cmd{Path: launch.Path, Args: launch.Args, Dir: launch.Worktree, Env: engineEnv, Stdin: strings.NewReader(contract + string(prompt)), Stdout: activity, Stderr: log, WaitDelay: 250 * time.Millisecond, SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
	cleanupIsolation := func() {}
	defer func() { cleanupIsolation() }()
	// The bypass flag is only emitted for externally isolated Codex jobs.
	if launch.ClusterImage != "" {
		finish, err := clusterIsolateLinux(home, dir, run, launch, cmd, log)
		if err != nil {
			reason = "job container: " + err.Error()
			return nil
		}
		cleanupIsolation = func() {
			changed, err := finish()
			codexLoginChanged = changed
			if err != nil {
				state, reason = jobs.Unknown, "container termination requires reconciliation"
			}
		}
	} else if slices.Contains(launch.Args, "--dangerously-bypass-approvals-and-sandbox") {
		finish, err := jobsIsolateCodexCommand(home, dir, run.ResultDir, cmd, log, jobsSandboxOptions{State: launch.State, Browser: launch.Browser})
		if err != nil {
			reason = "job sandbox: " + err.Error()
			return nil
		}
		cleanupIsolation = func() { codexLoginChanged = finish() }
	}
	// Strip inherited job-state variables even for non-state jobs.
	cleanEnv := cmd.Env[:0]
	for _, kv := range cmd.Env {
		if !strings.HasPrefix(kv, "PTLN_JOB_STATE_IN=") && !strings.HasPrefix(kv, "PTLN_JOB_STATE_OUT=") {
			cleanEnv = append(cleanEnv, kv)
		}
	}
	cmd.Env = cleanEnv
	if launch.State {
		cmd.Env = append(cmd.Env, "PTLN_JOB_STATE_IN="+filepath.Join(launch.Worktree, ".job-state"), "PTLN_JOB_STATE_OUT="+filepath.Join(run.ResultDir, "state"))
	}
	cmd.Env = append(cmd.Env, "PTLN_JOB_TOKEN="+launch.Token, "PTLN_JOB_RESULT_DIR="+run.ResultDir)
	// A pending Stop or expired deadline must not start an engine after setup.
	select {
	case <-stop:
		state, reason = jobs.Stopped, "stopped"
		return nil
	default:
	}
	if !time.Now().Before(budgetEnd) {
		state, reason = jobs.TimedOut, "deadline exceeded"
		return nil
	}
	activity.secrets = append(activity.secrets, jobsActivitySecrets(cmd.Env, os.Environ())...)
	_, _ = r.update(id, func(run *jobs.Run) error { run.StartPhase("engine", "", time.Now()); return nil })
	if err := cmd.Start(); err != nil {
		reason = "start engine: " + err.Error()
		return nil
	}
	meta.EnginePID, meta.EnginePGID = cmd.Process.Pid, cmd.Process.Pid
	stopGroup = meta.EnginePGID
	if err := writeJobsJSON(filepath.Join(dir, "supervisor.json"), meta); err != nil {
		_ = unix.Kill(-meta.EnginePGID, unix.SIGKILL)
		_ = cmd.Wait()
		reason = err.Error()
		return nil
	}
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		// A descendant keeping stdout open must not keep a completed engine alive.
		if errors.Is(err, exec.ErrWaitDelay) {
			err = nil
		}
		done <- err
	}()
	timer := time.NewTimer(time.Until(budgetEnd))
	defer timer.Stop()
	tracker := jobsProcessTracker{seen: make(map[string]jobsObservedProcess), log: log, path: filepath.Join(dir, "observed-processes.json")}
	tracker.sample(meta.EnginePID)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	waited := false
	// Once the engine has written a valid result it has finished its work: if it does not exit
	// within resultGrace (a child holding its output open, a CLI that hangs on exit), it is stopped
	// and the run ends by its result, not at its limit. Browser runs verify after the engine exits,
	// so they keep waiting for that exit.
	var resultDue <-chan time.Time
	resultStop := false
running:
	for {
		select {
		case <-tick.C:
			tracker.sample(meta.EnginePID)
			if resultDue == nil && !run.BrowserRequired {
				if _, err := readJobsRunResult(run, launch.Token); err == nil {
					resultDue = time.After(resultGrace)
				}
			}
		case <-resultDue:
			fmt.Fprintf(log, "engine still running %s after its result; stopping it\n", resultGrace)
			resultStop = true
			break running
		case <-stop:
			state, reason = jobs.Stopped, "stopped"
			break running
		case <-timer.C:
			state, reason = jobs.TimedOut, "deadline exceeded"
			break running
		case engineErr = <-done:
			waited = true
			select {
			case <-stop:
				state, reason = jobs.Stopped, "stopped"
			default:
				if !time.Now().Before(budgetEnd) {
					state, reason = jobs.TimedOut, "deadline exceeded"
				} else {
					engineExited = true
					if run.BrowserRequired && engineErr == nil {
						cleanupIsolation()
						cleanupIsolation = func() {}
						res, resultErr := readJobsRunResult(run, launch.Token)
						if state != jobs.Unknown && resultErr == nil && res.Status == jobs.Succeeded {
							_, _ = r.update(id, func(run *jobs.Run) error {
								run.StartPhase("verify", "browser", time.Now())
								return nil
							})
							var verifyState jobs.State
							var verifyReason string
							browserVerified, browserErr, verifyState, verifyReason = jobsRunBrowserVerification(setupCtx, stop, dir, run, launch, cmd, log)
							if verifyState != "" {
								state, reason = verifyState, verifyReason
							}
						}
					}
					return nil
				}
			}
			break running
		}
	}
	tracker.sample(meta.EnginePID)
	jobsStopProcessGroup(meta.EnginePGID, done, waited, log)
	leftovers, inspected = tracker.settle(launch.Worktree, meta.EnginePGID, time.Second)
	stopVerified, scanned = inspected && len(leftovers) == 0, true
	if resultStop {
		// Ended by its result: the deferred finish takes the state from result.json and delivers.
		engineExited, engineErr = true, nil
		if len(leftovers) > 0 {
			fmt.Fprintf(log, "%d processes of the engine remain after its result\n", len(leftovers))
		}
	}
	return nil
}

// Retention is enforced on the next start; no background scheduler is needed.
func (r *localJobsRunner) pruneWorktrees(runs []jobs.Run) {
	for _, run := range runs {
		if !run.State.Terminal() || run.Ended.IsZero() || time.Since(run.Ended) < 7*24*time.Hour {
			continue
		}
		var launch jobsLaunch
		if readJobsJSON(filepath.Join(r.store.Dir(run.JobID, run.ID), "launch.json"), &launch) != nil {
			continue
		}
		expected := filepath.Join(r.base(), "worktrees", run.ID)
		if launch.Worktree != expected {
			continue
		}
		_ = exec.Command("git", "-C", launch.Repo, "worktree", "remove", "--force", expected).Run()
	}
}

// jobsEngineExitReason names how the engine ended: its exit code, or the signal that killed it.
func jobsEngineExitReason(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return "engine killed by " + ws.Signal().String()
		}
		return fmt.Sprintf("engine exited %d", exit.ExitCode())
	}
	return "engine failed: " + err.Error()
}

// jobsOnlyFinishing reports whether the job has runs and none of them still holds the lock by
// state, i.e. any current holder of the flock is a supervisor finishing after a terminal state.
func (r *localJobsRunner) jobsOnlyFinishing(jobID string) bool {
	history, err := r.List(jobID)
	if err != nil || len(history) == 0 {
		return false
	}
	for _, old := range history {
		if !old.State.Terminal() || old.HoldsLock() {
			return false
		}
	}
	return true
}

// jobsWaitLock retries a non-blocking exclusive flock until it succeeds or the wait ends.
func jobsWaitLock(ctx context.Context, lock *os.File, wait time.Duration) error {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	retry := time.NewTicker(20 * time.Millisecond)
	defer retry.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return jobs.ErrBusy
		case <-retry.C:
		}
	}
}
