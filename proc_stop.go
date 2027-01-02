package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Stopping what a session started. Only entries on a list (or a "started before tracking" item the
// person picked) ever reach here, and each identity is checked again immediately before every
// signal: a process by PID and start time, a container by its immutable ID. Signals go to single
// processes, never a group: SIGTERM, then after the grace SIGKILL to those still alive with the
// same identity. A container gets `docker stop <id>`. Every signal asks realSession first
// (session_guard.go): these processes were not started by this one.

// procKillGrace is how long a process gets after SIGTERM; a variable so tests wait less.
var procKillGrace = 10 * time.Second

// procStopped is how one entry went.
type procStopped struct {
	Entry procEntry `json:"entry"`
	How   string    `json:"how,omitempty"` // SIGTERM, SIGKILL after 10s, docker stop
	Gone  bool      `json:"gone,omitempty"`
	Err   string    `json:"error,omitempty"`
}

// procIdentity says whether pid runs now with this start time (a zombie does not count); a
// variable so tests can stand in.
var procIdentity = func(pid int, start string) bool {
	got, ok := procStartOf(pid)
	return ok && got == start
}

// procStartOf reads one process's start time, as identities hold it; not for a zombie.
func procStartOf(pid int) (string, bool) {
	if pid <= 1 || pid == os.Getpid() {
		return "", false
	}
	if runtime.GOOS == "linux" {
		boot, ok := linuxBootTime()
		_, _, state, ticks, _, ok2 := linuxStat(pid)
		if !ok || !ok2 || state == 'Z' {
			return "", false
		}
		return linuxStart(boot, ticks), true
	}
	cmd := exec.Command("ps", "-o", "stat=,lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C")
	out, err := cmd.Output()
	f := strings.Fields(string(out))
	if err != nil || len(f) < 6 || strings.HasPrefix(f[0], "Z") {
		return "", false
	}
	at, err := time.Parse(psStartLayout, strings.Join(f[1:6], " "))
	if err != nil {
		return "", false
	}
	return procStamp(at), true
}

// procKill sends sig to one process this process did not start, when realSession allows it.
func procKill(pid int, sig syscall.Signal) error {
	if err := realSession(); err != nil {
		return err
	}
	if pid <= 1 || pid == os.Getpid() {
		return fmt.Errorf("pid %d is never signalled", pid)
	}
	return syscall.Kill(pid, sig)
}

// procDocker runs the real docker (never the wrapper) for a stop, when realSession allows it.
func procDocker(args ...string) ([]byte, error) {
	if err := realSession(); err != nil {
		return nil, err
	}
	real, ok := realDockerPath("docker")
	if !ok {
		return nil, fmt.Errorf("docker is not installed")
	}
	return exec.Command(real, args...).CombinedOutput()
}

// containerRunning: a container with exactly this ID runs now.
func containerRunning(id string) (bool, error) {
	out, err := procDocker("ps", "-q", "--no-trunc", "--filter", "id="+id)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Fields(string(out)) {
		if line == id {
			return true, nil
		}
	}
	return false, nil
}

// procStop stops entries, re-checking each identity first, and says how each went.
func procStop(entries []procEntry) []procStopped {
	out := make([]procStopped, len(entries))
	var waiting []int
	for i, e := range entries {
		out[i].Entry = e
		if e.isContainer() {
			running, err := containerRunning(e.Container)
			switch {
			case err != nil:
				out[i].Err = firstLineOf(err.Error())
			case !running:
				out[i].Gone = true
			default:
				if b, err := procDocker("stop", e.Container); err != nil {
					out[i].Err = firstLineOf(strings.TrimSpace(string(b)) + " " + err.Error())
				} else {
					out[i].How = "docker stop"
				}
			}
			continue
		}
		if !procIdentity(e.PID, e.Start) {
			out[i].Gone = true
			continue
		}
		if err := procKill(e.PID, syscall.SIGTERM); err != nil {
			out[i].Err = err.Error()
			continue
		}
		out[i].How = "SIGTERM"
		waiting = append(waiting, i)
	}
	deadline := time.Now().Add(procKillGrace)
	for len(waiting) > 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		still := waiting[:0]
		for _, i := range waiting {
			if procIdentity(entries[i].PID, entries[i].Start) {
				still = append(still, i)
			}
		}
		waiting = still
	}
	for _, i := range waiting { // the same process, still there after the grace
		if !procIdentity(entries[i].PID, entries[i].Start) {
			continue
		}
		if err := procKill(entries[i].PID, syscall.SIGKILL); err != nil {
			out[i].Err = err.Error()
			continue
		}
		out[i].How = "SIGKILL after " + procKillGrace.String()
	}
	return out
}

// procAuthorize keeps the entries that are on a list now with the same identity, taking the
// stored entry (so a match kind cannot be claimed); allowBefore admits "started before tracking"
// items the person picked. The rest are returned as refused.
func procAuthorize(st procState, want []procEntry, allowBefore bool) (ok, refused []procEntry) {
	known := map[string]procEntry{}
	for _, s := range st.Sessions {
		for _, e := range s.Entries {
			known[e.ident()] = e
		}
	}
	if allowBefore {
		for _, e := range st.Before {
			known[e.ident()] = e
		}
	}
	for _, w := range want {
		if e, found := known[w.ident()]; found {
			ok = append(ok, e)
		} else {
			refused = append(refused, w)
		}
	}
	return ok, refused
}

// procStoppable is what stops without being named: everything but folder and compose matches.
func procStoppable(entries []procEntry) (stop []procEntry, matched int) {
	for _, e := range entries {
		if e.matchedOnly() {
			matched++
			continue
		}
		stop = append(stop, e)
	}
	return stop, matched
}

// procFreed is the closing line: memory (processes only), ports, and containers.
func procFreed(results []procStopped) string {
	mb, containers := 0, 0
	var ports []int
	for _, r := range results {
		if r.How == "" {
			continue
		}
		if r.Entry.isContainer() {
			containers++
		} else {
			mb += r.Entry.MemMB
		}
		for _, p := range r.Entry.Ports {
			ports = addPort(ports, p)
		}
	}
	text := fmt.Sprintf("Freed %d MB", mb)
	if len(ports) > 0 {
		text += " and ports " + psPorts(ports)
	}
	if containers > 0 {
		text += fmt.Sprintf(" + %d %s", containers, plural(containers, "container", "containers"))
	}
	return text
}

// procStopLine is one result as the CLI prints it.
func procStopLine(r procStopped) string {
	e := r.Entry
	what, label := strconv.Itoa(e.PID), oneRow(chatSafe(e.Command))
	if e.isContainer() {
		what, label = "⧉ "+e.Name, e.Image+" "+shortID(e.Container)
	}
	switch {
	case r.Err != "":
		return "✗ " + what + " " + label + ": " + r.Err
	case r.Gone:
		return "· " + what + " already gone"
	}
	return "✓ stopped " + what + " " + label + " (" + r.How + ")"
}

func shortID(id string) string { return id[:min(12, len(id))] }
