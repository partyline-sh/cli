package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"partyline.sh/partyline/internal/cluster"
	"partyline.sh/partyline/internal/jobs"
)

var clusterProject = regexp.MustCompile(`^[a-zA-Z0-9._-]+(/[a-zA-Z0-9._-]+)+$`)
var clusterCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func clusterJobPolicy(d jobs.Definition) error {
	if d.Coordination.Mode != jobs.ModeCoordinated || !clusterProject.MatchString(d.RepoID) || d.Coordination.Remote != "origin" || d.Job.On.Schedule == "" {
		return errors.New("coordinated schedules require a canonical origin repository and branch ref")
	}
	if d.Job.State {
		return errors.New("coordinated schedules require stateless jobs until state can follow a worker assignment")
	}
	if d.Has(jobs.CapFull) {
		return errors.New("coordinated jobs require a sandboxed engine")
	}
	return nil
}

type clusterJob struct {
	spec cluster.Spec
	row  jobRow
}

// Only the worker's job runtime can qualify it for a browser-required job.
// Web-service health is a separate probe and may describe another environment.
func (n clusterNode) filterClusterJobs(ctx context.Context, defs map[string]clusterJob, now time.Time) bool {
	var browserChecked, browserReady bool
	for key, j := range defs {
		if !n.clusterEngineEligible(j.row, now) {
			delete(defs, key)
			continue
		}
		if j.row.Def.Job.Browser != "required" {
			continue
		}
		if !browserChecked {
			browserReady = n.clusterBrowserEligible(ctx, now)
			browserChecked = true
		}
		if !browserReady {
			delete(defs, key)
		}
	}
	return browserReady
}

func (n clusterNode) clusterEngineEligible(row jobRow, now time.Time) bool {
	if clusterServicePath(n.dir) != nil || clusterServicePath(n.home) != nil || clusterServicePath(row.Repo) != nil {
		return false
	}
	if n.runner != nil {
		return true
	}
	if boundaryAllowsLaunch(&Spec{Run: "job", Label: "job " + row.Def.ID(), Dir: row.Repo}) != nil ||
		codexJobRefused(row.Def.Job.Engine, row.Def.ID()) != nil {
		return false
	}
	if runtime.GOOS == "linux" {
		return n.linuxEligible(row.Def, now)
	}
	if jobsEngineSupported(row.Def) != nil {
		return false
	}
	_, err := exec.LookPath(row.Def.Job.Engine)
	return err == nil
}

func (n clusterNode) clusterBrowserEligible(ctx context.Context, now time.Time) bool {
	browser := jobsHostBrowser()
	image := n.linuxImage()
	var probe func() bool
	key := browser
	switch {
	case n.runner != nil && n.runner.engineCommand != nil:
		probe = func() bool { return jobsHostBrowserProbe(ctx, n.dir, n.home, browser, false) }
	case runtime.GOOS == "linux":
		key = image
		probe = func() bool { return clusterLinuxBrowserProbe(ctx, n.dir, image, io.Discard) == nil }
	default:
		probe = func() bool { return jobsHostBrowserProbe(ctx, n.dir, n.home, browser, true) }
	}
	p := n.linuxProbe
	if p == nil {
		return probe()
	}
	if p.browserRuntime != key || p.browserChecked.IsZero() || now.Sub(p.browserChecked) >= time.Minute {
		p.browserReady = probe()
		p.browserRuntime = key
		p.browserChecked = now
	}
	return p.browserReady
}

func (n clusterNode) jobsActions() *localJobsActions {
	if n.runner != nil {
		return newJobsActions(n.home, n.runner.store, n.runner).(*localJobsActions)
	}
	a := newJobsActions(n.home, jobs.Store{Root: filepath.Join(n.home, ".partyline", "jobs", "runs")}, nil).(*localJobsActions)
	if runtime.GOOS == "linux" {
		a.runner.(*localJobsRunner).clusterImage = n.linuxImage()
	}
	return a
}
func clusterPin(row jobRow) (string, error) {
	if err := clusterJobPolicy(row.Def); err != nil {
		return "", err
	}
	// Read the checked-out branch directly. The configured ref is compared as
	// data, never evaluated as a revision or passed to a shell.
	b, err := exec.Command("git", "-C", row.Repo, "symbolic-ref", "--quiet", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(b)) != "refs/heads/"+strings.TrimPrefix(row.Def.Coordination.Ref, "refs/heads/") {
		return "", errors.New("configured branch is not checked out")
	}
	b, err = exec.Command("git", "-C", row.Repo, "rev-parse", "HEAD").Output()
	pin := strings.TrimSpace(string(b))
	if err != nil || !clusterCommit.MatchString(pin) {
		return "", errors.New("checkout has no verified commit")
	}
	if row.Def.Job.Browser == "required" {
		if _, err := jobsPinnedBrowserScript(row.Repo, pin, row.Def); err != nil {
			return "", err
		}
	}
	return pin, nil
}
func (n clusterNode) approvedJobs() (map[string]clusterJob, error) {
	a := n.jobsActions()
	a.viewOnly = true
	rows, err := a.Rows()
	if err != nil {
		return nil, err
	}
	result := map[string]clusterJob{}
	duplicate := map[string]bool{}
	for _, row := range rows {
		if !row.Approved || row.Paused || len(row.Problems) > 0 || row.Def.Coordination.Mode != jobs.ModeCoordinated {
			continue
		}
		pin, err := clusterPin(row)
		if err != nil {
			continue
		}
		id := row.Def.ID()
		if _, ok := result[id]; ok {
			duplicate[id] = true
		}
		result[id] = clusterJob{cluster.Spec{Job: id, Definition: row.Def.Hash(), Head: pin}, row}
	}
	for id := range duplicate {
		delete(result, id)
	}
	return result, nil
}
func clusterCatchup(d jobs.Definition) time.Duration {
	if d.Job.Catchup != "" {
		v, _ := time.ParseDuration(d.Job.Catchup)
		return v
	}
	return 6 * time.Hour
}
func clusterValidSlot(d jobs.Definition, slot, now time.Time) bool {
	if slot.After(now) || now.Sub(slot) >= clusterCatchup(d) || slot.Second() != 0 || slot.Nanosecond() != 0 {
		return false
	}
	return nextJobsRun(d.Job.On.Schedule, d.Coordination.TZ, slot.Add(-time.Minute)).Equal(slot) && nextJobsRun(d.Job.On.Schedule, d.Coordination.TZ, slot).After(now)
}

func (n clusterNode) scheduleLoop(ctx context.Context, db *cluster.Store) {
	for {
		if err := n.schedule(db, time.Now()); err != nil {
			fmt.Fprintln(os.Stderr, "cluster schedule unavailable:", jobsText(err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
	}
}
func (n clusterNode) schedule(db *cluster.Store, now time.Time) error {
	defs, err := n.approvedJobs()
	if err != nil {
		return err
	}
	active := make([]string, 0, len(defs))
	for id := range defs {
		active = append(active, id)
	}
	if err := db.SkipInactive(active, now); err != nil {
		return err
	}
	for job, j := range defs {
		cursor, err := db.Cursor(job)
		if err != nil {
			return err
		}
		if cursor.IsZero() {
			cursor = now.Truncate(time.Minute).Add(-time.Second)
		}
		d := j.row.Def
		for i := 0; i < 256; i++ {
			slot := nextJobsRun(d.Job.On.Schedule, d.Coordination.TZ, cursor)
			if slot.IsZero() || slot.After(now) {
				cursor = now
				break
			}
			state := "queued"
			if !clusterValidSlot(d, slot, now) {
				state = "missed"
			}
			if err = db.Schedule(j.spec, slot, state); err != nil {
				return err
			}
			cursor = slot
		}
		if err = db.Advance(job, cursor); err != nil {
			return err
		}
	}
	// A pending assignment cannot outlive its approved checkout, definition,
	// schedule window, or permission. Running attempts retain their owner.
	queued, err := db.Pending()
	if err != nil {
		return err
	}
	for _, t := range queued {
		j, ok := defs[t.Job]
		if !ok || j.spec != t.Spec || !clusterValidSlot(j.row.Def, t.Slot, now) {
			if err = db.Miss(t.ID); err != nil {
				return err
			}
		}
	}
	return nil
}
func clusterSpecs(defs map[string]clusterJob) (specs []cluster.Spec, projects []string) {
	seen := map[string]bool{}
	for _, j := range defs {
		specs = append(specs, j.spec)
		seen[j.row.Def.RepoID] = true
	}
	for p := range seen {
		projects = append(projects, p)
	}
	slices.Sort(projects)
	return
}
