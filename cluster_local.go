package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// Stateful jobs stay on the coordinator. Their local identity, run store,
// state lock and Slack receipts never enter the worker assignment protocol.
func (n clusterNode) localScheduleImage() string {
	role, err := n.role()
	if err != nil || role != "coordinator" || os.Getenv("PARTYLINE_SERVICE_ROOT") != n.home || !filepath.IsAbs(n.home) {
		return ""
	}
	return n.linuxImage()
}
func (n clusterNode) localSchedulesEnabled() bool {
	var pinned string
	return readJobsJSON(filepath.Join(n.dir, "local-schedules.json"), &pinned) == nil && pinned != "" && pinned == n.localScheduleImage()
}
func (n clusterNode) localSchedulesCLI(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("use cluster local-schedules status, enable or disable")
	}
	role, err := n.role()
	if err != nil {
		return err
	}
	if role != "coordinator" {
		return errors.New("local schedules belong to the coordinator")
	}
	var image string
	switch args[0] {
	case "status":
	case "enable", "disable":
		if args[0] == "enable" {
			image = n.localScheduleImage()
			if runtime.GOOS != "linux" || image == "" {
				return errors.New("select a pinned Linux image in the coordinator service profile first")
			}
		}
		// The scheduler holds schedule.lock until dispatch has returned.
		// Disabling waits for that handoff before reporting success.
		if err := withJobsFileLock(filepath.Join(n.home, ".partyline", "jobs", "schedule.lock"), func() error {
			if err := writeJobsJSON(filepath.Join(n.dir, "local-schedules.json"), image); err != nil {
				return err
			}
			return syncClusterDir(n.dir)
		}); err != nil {
			return err
		}
	default:
		return errors.New("use cluster local-schedules status, enable or disable")
	}
	fmt.Fprintln(out, "Coordinator local schedules enabled:", n.localSchedulesEnabled())
	return nil
}

func (n clusterNode) localScheduleLoop(ctx context.Context) {
	var scheduler *jobsScheduler
	var image string
	for ctx.Err() == nil {
		// A disabled profile must not consume schedule slots or recover pending work.
		if n.localSchedulesEnabled() {
			if current := n.localScheduleImage(); current != "" {
				if scheduler == nil || image != current {
					image = current
					store := jobs.Store{Root: filepath.Join(n.home, ".partyline", "jobs", "runs")}
					scheduler = newJobsScheduler(n.home, store, nil)
				}
				if err := scheduler.step(time.Now()); err != nil {
					fmt.Fprintln(os.Stderr, "coordinator local schedules:", jobsText(err.Error()))
				}
			}
		} else {
			scheduler = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
	}
}
func (r *localJobsRunner) localNode() clusterNode {
	return clusterNode{home: r.home, dir: filepath.Join(r.home, ".partyline", "cluster")}
}
func (r *localJobsRunner) containerJob(d jobs.Definition) bool {
	return r.clusterImage != "" && (d.Coordination.Mode == jobs.ModeCoordinated || (r.coordinatorLocal && d.Coordination.Mode == jobs.ModeLocalOnly))
}
func (r *localJobsRunner) checkCoordinatorJob(d jobs.Definition) error {
	if !r.coordinatorLocal || d.Coordination.Mode != jobs.ModeLocalOnly || d.Has(jobs.CapFull) || d.Job.Engine != "codex" || r.localNode().localScheduleImage() != r.clusterImage || r.clusterImage == "" {
		return jobs.ErrUnsupported
	}
	return clusterCheckLinuxEngine(r.localNode().dir, r.clusterImage, d)
}
