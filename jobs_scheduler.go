package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
	"gopkg.in/yaml.v3"
	"partyline.sh/partyline/internal/jobs"
)

// The watcher only queues work. All filesystem reads, reloads, history recovery,
// and starts happen in this worker; overlapping ticks are coalesced.
type jobsScheduler struct {
	actions *localJobsActions
	busy    atomic.Bool
	stamps  map[string]os.FileInfo
	prompts []string
	rows    []jobRow
	post    func(string, string) error
}
type jobsScheduleState struct {
	Cursors map[string]time.Time `json:"cursors"`
	Pending []jobsScheduledRun   `json:"pending,omitempty"`
	// Blocked is, per job, the latest slot missed because an earlier run held the lock. Once the
	// lock is released that one slot runs, if it is still inside the job's catchup window and no
	// later slot has come due; the earlier ones stay missed.
	Blocked map[string]time.Time `json:"blocked,omitempty"`
}
type jobsScheduledRun struct {
	Definition jobs.Definition `json:"definition"`
	Slot       time.Time       `json:"slot"`
	RunID      string          `json:"run_id,omitempty"`
}

func newJobsScheduler(home string, store jobs.Store, runner jobs.Runner) *jobsScheduler {
	return &jobsScheduler{actions: newJobsActions(home, store, runner).(*localJobsActions), post: postJobsRoomNote}
}
func (s *jobsScheduler) tick(now time.Time) {
	if !s.busy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.busy.Store(false)
		if err := s.step(now); err != nil {
			fmt.Fprintf(os.Stderr, "jobs scheduler: %v\n", err)
		}
	}()
}

// Watch definitions and their prompt files as well as machine policy. Rows is
// deliberately reused only on a stat change, never on the watcher goroutine.
func (s *jobsScheduler) reload() error {
	a := s.actions
	paths := []string{filepath.Join(a.dir, "repos.json"), filepath.Join(a.dir, "paused.json"), a.approvals.path}
	var repos []string
	if err := readJobsJSON(paths[0], &repos); err != nil {
		return err
	}
	for _, repo := range repos {
		paths = append(paths, jobsYAMLPath(repo), filepath.Join(repo, ".git"), filepath.Join(repo, ".git", "config"))
	}
	paths = append(paths, s.prompts...)
	stamps := map[string]os.FileInfo{}
	changed := s.stamps == nil
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, unix.ENOTDIR) {
			return err
		}
		stamps[path] = info
		old, exists := s.stamps[path]
		if !exists || (old == nil) != (info == nil) || (old != nil && info != nil && (!os.SameFile(old, info) || old.Size() != info.Size() || !old.ModTime().Equal(info.ModTime()))) {
			changed = true
		}
	}
	if len(stamps) != len(s.stamps) {
		changed = true
	}
	if !changed {
		return nil
	}
	rows, err := a.Rows()
	if err != nil {
		return err
	}
	s.prompts = nil
	for _, repo := range repos {
		if n, err := jobsYAML(repo); err == nil {
			var f jobs.File
			if n.Decode(&f) == nil {
				for _, j := range f.Jobs {
					if !filepath.IsLocal(j.Prompt) {
						continue
					}
					p := filepath.Join(repo, j.Prompt)
					s.prompts = append(s.prompts, p)
					stamps[p], _ = os.Stat(p)
				}
			}
		}
	}
	s.rows, s.stamps = rows, stamps
	return nil
}
func jobsSlot(t time.Time) string { return "schedule " + t.UTC().Format(time.RFC3339) }
func (s *jobsScheduler) missed(p jobsScheduledRun, now time.Time, reason string) error {
	// Deterministic ID makes recovery of a partially saved batch idempotent.
	key := sha256.Sum256([]byte(p.Definition.ID()))
	run := jobs.Run{ID: fmt.Sprintf("missed-%x-%s", key[:12], p.Slot.UTC().Format("20060102T150405Z")), JobID: p.Definition.ID(), DefinitionHash: p.Definition.Hash(), Slot: jobsSlot(p.Slot), State: jobs.Missed, Started: p.Slot, Ended: now, Reason: reason}
	if len(p.Definition.Job.Notify) > 0 {
		run.Notify = &jobs.Delivery{Status: "skipped", Updated: now}
	}
	return s.actions.store.Save(run)
}

// holder is the run that keeps the job's lock, or nil when none does.
func (s *jobsScheduler) holder(jobID string) (*jobs.Run, error) {
	history, err := s.actions.store.List(jobID)
	if err != nil {
		return nil, err
	}
	for _, run := range history {
		if !run.State.Terminal() {
			run, err = s.currentRun(jobID, run.ID)
			if err != nil {
				return nil, err
			}
		}
		if run.HoldsLock() {
			return &run, nil
		}
	}
	return nil, nil
}

// Terminal records need no process reconciliation or record rewrite.
func (s *jobsScheduler) currentRun(jobID, runID string) (jobs.Run, error) {
	run, err := s.actions.store.Get(jobID, runID)
	if err != nil || run.State.Terminal() {
		return run, err
	}
	if runner, ok := s.actions.runner.(*localJobsRunner); ok {
		return runner.getForJob(jobID, runID)
	}
	return s.actions.runner.Get(runID)
}
func (s *jobsScheduler) step(now time.Time) error {
	if err := os.MkdirAll(s.actions.dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(s.actions.dir, "schedule.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	if err := s.reload(); err != nil {
		return err
	}
	path := filepath.Join(s.actions.dir, "schedule.json")
	state := jobsScheduleState{Cursors: map[string]time.Time{}}
	if err := readJobsJSON(path, &state); err != nil {
		return err
	}
	if state.Cursors == nil {
		state.Cursors = map[string]time.Time{}
	}
	if state.Blocked == nil {
		state.Blocked = map[string]time.Time{}
	}
	// A crash between durable claim and Start must never retry the slot. Find a
	// run already created by Start, or expose the interrupted claim as missed.
	pending := state.Pending
	state.Pending = nil
	for _, p := range pending {
		if p.RunID == "" {
			runs, err := s.actions.store.List(p.Definition.ID())
			if err != nil {
				return err
			}
			for _, run := range runs {
				// A missed record of the same slot (a catch-up after a held lock) is not a start.
				if run.Slot == jobsSlot(p.Slot) && run.State != jobs.Missed {
					p.RunID = run.ID
					break
				}
			}
			if p.RunID == "" {
				if err := s.missed(p, now, "scheduler interrupted before start was confirmed"); err != nil {
					return err
				}
				continue
			}
		}
		run, err := s.currentRun(p.Definition.ID(), p.RunID)
		if errors.Is(err, jobs.ErrNoRun) {
			if err := s.missed(p, now, "scheduler interrupted before start was confirmed"); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !run.State.Terminal() {
			state.Pending = append(state.Pending, p)
			continue
		}
		if err := s.post(run.ID, jobsCompletionNote(p, run)); err != nil {
			return err
		}
	}
	var starts []jobsScheduledRun
	for _, row := range s.rows {
		d := row.Def
		if d.ID() == "#" || d.Job.On.Schedule == "" || d.Coordination.Mode != jobs.ModeLocalOnly {
			continue
		}
		cursor, exists := state.Cursors[d.ID()]
		if !exists {
			cursor = now.Truncate(time.Minute).Add(-time.Nanosecond)
		}
		if cursor.After(now) {
			continue
		}
		if !row.Approved || row.Paused || len(row.Problems) > 0 {
			state.Cursors[d.ID()] = now
			delete(state.Blocked, d.ID()) // a paused or changed job does not catch up an old slot
			continue
		}
		catchup := 6 * time.Hour
		if d.Job.Catchup != "" {
			catchup, err = time.ParseDuration(d.Job.Catchup)
			if err != nil {
				continue
			}
		}
		// Limit each pass so a long absence cannot monopolize the worker. Looking
		// one slot ahead still identifies the latest missed slot across batches.
		var held *jobs.Run
		looked, due := false, false
		for count := 0; count < 256; count++ {
			slot := nextJobsRun(d.Job.On.Schedule, d.Coordination.TZ, cursor).UTC()
			if slot.IsZero() || slot.After(now) {
				break
			}
			due = true
			if count == 0 {
				if held, err = s.holder(d.ID()); err != nil {
					return err
				}
				looked = true
			}
			p := jobsScheduledRun{Definition: d, Slot: slot}
			next := nextJobsRun(d.Job.On.Schedule, d.Coordination.TZ, slot)
			if held != nil {
				if err := s.missed(p, now, jobsHolderReason(*held)); err != nil {
					return err
				}
				state.Blocked[d.ID()] = slot
			} else if !next.IsZero() && !next.After(now) {
				if err := s.missed(p, now, "superseded by a later scheduled slot"); err != nil {
					return err
				}
			} else if now.Sub(slot) > 0 && now.Sub(slot) >= catchup {
				if err := s.missed(p, now, "outside catchup window"); err != nil {
					return err
				}
			} else {
				starts = append(starts, p)
				state.Pending = append(state.Pending, p)
			}
			cursor = slot
		}
		state.Cursors[d.ID()] = cursor
		// The latest slot missed to a held lock runs once when the lock is released and no
		// later slot came due meanwhile (that one runs instead, or was handled above).
		if blocked, ok := state.Blocked[d.ID()]; ok {
			if !looked {
				if held, err = s.holder(d.ID()); err != nil {
					return err
				}
			}
			if held == nil {
				delete(state.Blocked, d.ID())
				if !due && now.Sub(blocked) < catchup {
					p := jobsScheduledRun{Definition: d, Slot: blocked}
					starts = append(starts, p)
					state.Pending = append(state.Pending, p)
				}
			}
		}
	}
	if err := writeJobsJSON(path, state); err != nil {
		return err
	}
	// A power loss after dispatch must not erase the claim and replay delivery.
	if len(starts) > 0 {
		if err := syncClusterDir(s.actions.dir); err != nil {
			return err
		}
	}
	// Start may do git work and wait for a supervisor handshake. Jobs start
	// independently; the watcher never waits for this batch.
	var wg sync.WaitGroup
	type outcome struct {
		run jobs.Run
		err error
	}
	results := make([]outcome, len(starts))
	for i, p := range starts {
		wg.Add(1)
		go func(i int, p jobsScheduledRun) {
			defer wg.Done()
			results[i].run, results[i].err = s.start(p)
		}(i, p)
	}
	wg.Wait()
	for i, p := range starts {
		result := results[i]
		for k := range state.Pending {
			if state.Pending[k].Definition.ID() == p.Definition.ID() && state.Pending[k].Slot.Equal(p.Slot) {
				if result.err == nil && result.run.ID != "" {
					state.Pending[k].RunID = result.run.ID
				} else {
					reason := "start refused: " + fmt.Sprint(result.err)
					if errors.Is(result.err, jobs.ErrBusy) {
						reason = "previous run still holding the lock"
						if h, err := s.holder(p.Definition.ID()); err == nil && h != nil {
							reason = jobsHolderReason(*h)
						}
					}
					if err := s.missed(p, now, reason); err != nil {
						return err
					}
					state.Pending = append(state.Pending[:k], state.Pending[k+1:]...)
				}
				break
			}
		}
	}
	return writeJobsJSON(path, state)
}

// Serialize policy changes with the final dispatch check. Re-read the selected
// definition so a prompt/YAML edit after reload cannot execute an old approval.
func (s *jobsScheduler) start(p jobsScheduledRun) (run jobs.Run, err error) {
	err = withJobsFileLock(filepath.Join(s.actions.dir, "service.lock"), func() error {
		if r, ok := s.actions.runner.(*localJobsRunner); ok && r.coordinatorLocal && !r.localNode().localSchedulesEnabled() {
			return jobs.ErrNotApproved
		}
		paused := map[string]bool{}
		if err := readJobsJSON(filepath.Join(s.actions.dir, "paused.json"), &paused); err != nil {
			return err
		}
		if paused[p.Definition.ID()] || !s.actions.approvals.Approved(p.Definition) {
			return jobs.ErrNotApproved
		}
		repo := ""
		for _, row := range s.rows {
			if row.Def.ID() == p.Definition.ID() {
				repo = row.Repo
				break
			}
		}
		n, err := jobsYAML(repo)
		if err != nil {
			return err
		}
		entries := jobsMapValue(n.Content[0], "jobs")
		if entries == nil || entries.Kind != yaml.MappingNode {
			return jobs.ErrNotApproved
		}
		found := false
		for i := 0; i+1 < len(entries.Content); i += 2 {
			if entries.Content[i].Value == p.Definition.Job.Name {
				setJobsMapValue(n.Content[0], "jobs", &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: entries.Content[i : i+2]})
				found = true
				break
			}
		}
		if !found {
			return jobs.ErrNotApproved
		}
		f, err := validateJobsDocument(repo, n)
		if err != nil {
			return err
		}
		prompt, err := jobsPrompt(repo, p.Definition.Job.Prompt)
		if err != nil {
			return err
		}
		current, err := jobs.NewDefinition(p.Definition.RepoID, f, p.Definition.Job.Name, prompt)
		if err != nil {
			return err
		}
		if current.Hash() != p.Definition.Hash() {
			return jobs.ErrNotApproved
		}
		return nil
	})
	if err != nil {
		return run, err
	}
	return s.actions.runner.Start(context.Background(), p.Definition, jobs.StartOptions{Slot: jobsSlot(p.Slot)})
}

func jobsCompletionNote(p jobsScheduledRun, run jobs.Run) string {
	loc, err := time.LoadLocation(p.Definition.Coordination.TZ)
	if err != nil {
		loc = time.UTC
	}
	status := string(run.State)
	if run.State == jobs.Succeeded {
		status = "✓"
	}
	summary := run.Reason
	if run.Result != nil {
		summary = run.Result.Summary
	}
	summary = strings.Join(strings.Fields(summary), " ")
	duration := run.Ended.Sub(run.Started).Round(time.Minute)
	if duration < 0 {
		duration = 0
	}
	minutes := int(duration / time.Minute)
	elapsed := fmt.Sprintf("%dm", minutes)
	if minutes >= 60 {
		elapsed = fmt.Sprintf("%dh%dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("⏰ %s %s %s · %s · %s", p.Definition.Job.Name, status, p.Slot.In(loc).Format("15:04"), summary, elapsed)
}
func postJobsRoomNote(runID, text string) error {
	return withChatLock(func(room *chatRoom) error {
		for _, m := range readChat() {
			if m.JobRunID == runID {
				return nil
			}
		}
		_, err := postLocked(room, chatMessage{From: "partyline", Name: "partyline", Note: true, Text: text, JobRunID: runID})
		return err
	})
}
