package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"partyline.sh/partyline/internal/jobs"
)

// An observation is evidence, not a claim of ownership. Engine tools may be
// launched by a separate service and never appear in this ancestry walk.
type jobsObservedProcess struct {
	PID       int    `json:"pid"`
	PPID      int    `json:"ppid"`
	PGID      int    `json:"pgid"`
	StartTime string `json:"start_time"`
	Command   string `json:"command"`
}

type jobsProcessTracker struct {
	seen map[string]jobsObservedProcess
	log  io.Writer
	path string
}

func jobsProcessOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// jobsPSOutput runs ps in UTC. lstart is printed in the local time zone, and a supervisor outlives
// a time zone change (seen on a laptop that travelled mid-run: the same engine was recorded at 11:32
// and 12:32), which would make one process look like two and a survivor look gone.
func jobsPSOutput(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", args...)
	cmd.Env = append(os.Environ(), "TZ=UTC")
	return cmd.Output()
}

func jobsProcessTable() (map[int]jobsObservedProcess, error) {
	topology, err := jobsPSOutput("-A", "-o", "pid=,ppid=,pgid=")
	if err != nil {
		return nil, err
	}
	identities, err := jobsPSOutput("-A", "-o", "pid=,lstart=,command=")
	if err != nil {
		return nil, err
	}
	table := make(map[int]jobsObservedProcess)
	for _, line := range strings.Split(string(topology), "\n") {
		var p jobsObservedProcess
		if _, err := fmt.Sscan(line, &p.PID, &p.PPID, &p.PGID); err == nil {
			table[p.PID] = p
		}
	}
	for _, line := range strings.Split(string(identities), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		p, ok := table[pid]
		if !ok {
			continue
		}
		p.StartTime = strings.Join(fields[1:6], " ")
		p.Command = strings.Join(fields[6:], " ")
		table[pid] = p
	}
	return table, nil
}

func jobsProcessKey(p jobsObservedProcess) string { return fmt.Sprintf("%d:%s", p.PID, p.StartTime) }

func (t *jobsProcessTracker) sample(root int) {
	table, err := jobsProcessTable()
	if err != nil {
		fmt.Fprintf(t.log, "process observation unavailable: %v\n", err)
		return
	}
	descendants := map[int]bool{root: true}
	for changed := true; changed; {
		changed = false
		for pid, p := range table {
			if !descendants[pid] && descendants[p.PPID] {
				descendants[pid] = true
				changed = true
			}
		}
	}
	for pid := range descendants {
		if p, ok := table[pid]; ok && p.StartTime != "" {
			t.seen[jobsProcessKey(p)] = p
		}
	}
	observed := make([]jobsObservedProcess, 0, len(t.seen))
	for _, p := range t.seen {
		observed = append(observed, p)
	}
	sort.Slice(observed, func(i, j int) bool {
		if observed[i].PID == observed[j].PID {
			return observed[i].StartTime < observed[j].StartTime
		}
		return observed[i].PID < observed[j].PID
	})
	if err := writeJobsJSON(t.path, observed); err != nil {
		fmt.Fprintf(t.log, "save process observations: %v\n", err)
	}
}

func jobsInsideWorktree(worktree, cwd string) bool {
	// macOS temp paths commonly use /var symlinks; compare physical paths.
	if resolved, err := filepath.EvalSymlinks(worktree); err == nil {
		worktree = resolved
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	rel, err := filepath.Rel(worktree, cwd)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func jobsProcessCWDs() (map[int]string, error) {
	cwds := make(map[int]string)
	if runtime.GOOS == "linux" {
		entries, err := os.ReadDir("/proc")
		if err != nil {
			return cwds, err
		}
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil || pid <= 0 {
				continue
			}
			if cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); err == nil {
				cwds[pid] = cwd
			}
		}
		return cwds, nil
	}
	// lsof field output preserves spaces in directory names.
	out, err := jobsProcessOutput("lsof", "-a", "-d", "cwd", "-Fpn")
	// lsof may return partial output when a process exits during enumeration.
	pid := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "p") {
			pid, _ = strconv.Atoi(line[1:])
		}
		if strings.HasPrefix(line, "n") && pid > 0 {
			cwds[pid] = line[1:]
		}
	}
	return cwds, err
}

// leftovers is every process of the run still alive: a sampled descendant with the same start
// time (so a reused PID is not counted), any member of the run's process group, and any process
// whose working directory is inside the worktree. inspected is false when the process table could
// not be read; then an empty list proves nothing.
func (t *jobsProcessTracker) leftovers(worktree string, pgid int) (result []jobs.Process, inspected bool) {
	table, err := jobsProcessTable()
	if err != nil {
		fmt.Fprintf(t.log, "leftover process scan unavailable: %v\n", err)
	}
	inspected = err == nil
	remaining := make(map[int]jobs.Process)
	for _, p := range t.seen {
		if live, ok := table[p.PID]; ok && live.StartTime == p.StartTime && jobsAlive(p.PID) {
			remaining[p.PID] = jobs.Process{PID: p.PID, Command: live.Command, StartTime: live.StartTime}
		}
	}
	if pgid > 0 {
		for pid, p := range table {
			if p.PGID == pgid && jobsAlive(pid) {
				remaining[pid] = jobs.Process{PID: pid, Command: p.Command, StartTime: p.StartTime}
			}
		}
	}
	cwds, err := jobsProcessCWDs()
	if err != nil {
		// The cwd scan only adds suspects; the process table above decides whether this was inspected.
		fmt.Fprintf(t.log, "leftover cwd scan unavailable: %v\n", err)
	}
	for pid, cwd := range cwds {
		if jobsInsideWorktree(worktree, cwd) && jobsAlive(pid) {
			p := table[pid]
			remaining[pid] = jobs.Process{PID: pid, Command: p.Command, StartTime: p.StartTime}
		}
	}
	result = make([]jobs.Process, 0, len(remaining))
	for _, p := range remaining {
		result = append(result, p)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].PID < result[j].PID })
	return result, inspected
}

// settle repeats the leftover scan for up to wait: a process killed a moment ago may still be
// listed until it is reaped.
func (t *jobsProcessTracker) settle(worktree string, pgid int, wait time.Duration) ([]jobs.Process, bool) {
	until := time.Now().Add(wait)
	for {
		left, inspected := t.leftovers(worktree, pgid)
		if !inspected || len(left) == 0 || !time.Now().Before(until) {
			return left, inspected
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// The leader exiting does not mean its children exited. Always escalate after
// grace, and bound the wait even if a process cannot be reaped after SIGKILL.
func jobsStopProcessGroup(pgid int, done <-chan error, waited bool, log io.Writer) {
	for _, sig := range []unix.Signal{unix.SIGTERM, unix.SIGKILL} {
		if err := unix.Kill(-pgid, sig); err != nil && err != unix.ESRCH {
			fmt.Fprintf(log, "signal process group %d: %v\n", pgid, err)
		}
		if sig == unix.SIGTERM {
			timer := time.NewTimer(250 * time.Millisecond)
			<-timer.C
		}
	}
	if !waited {
		select {
		case <-done:
		case <-time.After(time.Second):
			fmt.Fprintln(log, "process leader did not exit after SIGKILL")
		}
	}
}
