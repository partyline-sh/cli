package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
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

// Check both the checkout and temporary storage. They may be on different
// volumes. Before the first build the cache directory may not exist yet.
func loopFreeSpace(repo string) (float64, string, error) {
	free, err := freeGB(repo)
	location := "checkout"
	scratch, _ := loopScratchRoot()
	for _, dir := range []string{scratch, os.TempDir(), stateDir()} {
		if dir == "" {
			continue
		}
		for {
			if _, e := os.Stat(dir); !os.IsNotExist(e) || filepath.Dir(dir) == dir {
				break
			}
			dir = filepath.Dir(dir)
		}
		if avail, e := freeGB(dir); e == nil && (err != nil || avail < free) {
			free, err, location = avail, nil, "temporary files or state"
		}
	}
	return free, location, err
}

// waitForDisk returns once there is room to work, or false if r moved on meanwhile.
// An unreadable disk does not hold a loop up.
func waitForDisk(r *loopRun, out io.Writer) bool {
	was := ""
	waiting := false
	for {
		free, location, err := loopFreeSpace(r.Repo)
		cur, lerr := loadLoopRun(r.ID)
		if lerr != nil || cur.State != r.State || cur.Round != r.Round || cur.Builder != r.Builder {
			return false
		}
		if err != nil || free >= loopMinFreeGB {
			if waiting {
				diskNote(r, was, "disk_ok")
			}
			return true
		}
		if !waiting {
			waiting = true
			was = cur.Note
			note := fmt.Sprintf("waiting for disk space: %.0f GB free, needs %d (%s)", free, loopMinFreeGB, location)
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
