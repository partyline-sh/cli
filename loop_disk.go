package main

import (
	"fmt"
	"io"
	"syscall"
	"time"
)

// A build waits while the disk is nearly full: a full disk stops Docker and every other loop too. A
// round that has started is left to finish.

const loopMinFreeGB = 15

var loopDiskPoll = 30 * time.Second

// freeGB is the space left on path's disk. A variable so tests can fill it.
var freeGB = func(path string) (float64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return float64(st.Bavail) * float64(st.Bsize) / 1e9, nil
}

// waitForDisk returns once there is room to work in r's checkout, or false if r moved on meanwhile.
// An unreadable disk does not hold a loop up.
func waitForDisk(r *loopRun, out io.Writer) bool {
	was := ""
	for {
		free, err := freeGB(r.Repo)
		cur, lerr := loadLoopRun(r.ID)
		if lerr != nil || cur.State != r.State || cur.Round != r.Round || cur.Builder != r.Builder {
			return false
		}
		if err != nil || free >= loopMinFreeGB {
			if was != "" {
				diskNote(r, was, "disk_ok")
			}
			return true
		}
		if was == "" {
			was = cur.Note
			note := fmt.Sprintf("waiting for disk space: %.0f GB free, needs %d", free, loopMinFreeGB)
			fmt.Fprintln(out, "\n"+note)
			diskNote(r, note, "disk_low")
		}
		time.Sleep(loopDiskPoll)
	}
}

func diskNote(r *loopRun, note, event string) {
	_ = withRunLock(r.ID, func(cur *loopRun) error {
		if cur.State != r.State || cur.Round != r.Round {
			return nil
		}
		return cur.set(cur.State, note, event, nil)
	})
}
