package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var loopCheckStarted = processStarted

type loopCheckProcess struct {
	PID   int    `json:"pid"`
	PGID  int    `json:"pgid"`
	Start string `json:"start"`
}

// Keep the check's identity independently of its round controller: the check's
// process group can outlive that controller. The log selects the owned phase.
func loopCheckOutput(c *exec.Cmd, log *os.File) ([]byte, error) {
	var output bytes.Buffer
	c.Stdout, c.Stderr = &output, &output
	if err := c.Start(); err != nil {
		return nil, err
	}
	if log != nil {
		id := filepath.Base(filepath.Dir(log.Name()))
		name := filepath.Base(log.Name())
		if r, err := loadLoopRun(id); err == nil && filepath.Clean(log.Name()) == loopFile(r.ID, name) && strings.HasPrefix(name, "checks-") {
			identity := loopCheckProcess{PID: c.Process.Pid, PGID: c.Process.Pid, Start: strings.Join(strings.Fields(loopCheckStarted(c.Process.Pid)), " ")}
			writeLoopJSON(id, name+".process.json", identity)
			// Leave the identity on disk: a dead controller must still recognize the
			// child, and a stale record cannot match a reused pid's start identity.
		}
	}
	err := c.Wait()
	return output.Bytes(), err
}

func loopCheckAlive(r *loopRun, phase string, table map[int]jobsObservedProcess) bool {
	n := r.Round
	if phase == loopBaseline {
		n = 0
	}
	var identity loopCheckProcess
	readLoopJSON(r.ID, fmt.Sprintf("checks-%d.log.process.json", n), &identity)
	if identity.PID <= 0 || identity.Start == "" {
		return false
	}
	p, ok := table[identity.PID]
	return ok && p.PGID == identity.PGID && p.StartTime == identity.Start
}
