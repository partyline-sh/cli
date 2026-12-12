package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// The tray asks `ptln state` every few seconds, and working the state out reads every pane of the
// tmux server: with fifteen sessions, about 80 processes and over a second a time. So the
// background watcher works it out on its own schedule and leaves it in ~/.partyline/state.json;
// `ptln state` prints that file while it is fresh, and the tray reads it only when it changes. With
// no watcher (Partyline not running) `ptln state` works it out once itself, and the tray asks no
// more often than every 30 seconds.

var stateSnapshotEvery = 10 * time.Second

const stateSnapshotFresh = 30 * time.Second

func stateSnapshotPath() string { return filepath.Join(stateDir(), "state.json") }

// writeStateSnapshot writes the snapshot whole: a temporary file of its own, then a rename.
func writeStateSnapshot(ms machineState) error {
	if ms.At == "" {
		ms.At = time.Now().UTC().Format(time.RFC3339)
	}
	b, err := json.Marshal(ms)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir(), "state-*.json.tmp") // 0600
	if err != nil {
		return err
	}
	_, err = tmp.Write(append(b, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), stateSnapshotPath())
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// freshStateSnapshot is the snapshot when it was written within stateSnapshotFresh.
func freshStateSnapshot() ([]byte, bool) {
	info, err := os.Stat(stateSnapshotPath())
	if err != nil || time.Since(info.ModTime()) > stateSnapshotFresh {
		return nil, false
	}
	b, err := os.ReadFile(stateSnapshotPath())
	if err != nil || !json.Valid(b) {
		return nil, false
	}
	return b, true
}

// stateOutput is what `ptln state` prints: the watcher's snapshot, or the state worked out now.
func stateOutput() []byte {
	if b, ok := freshStateSnapshot(); ok {
		return b
	}
	b, _ := json.Marshal(currentMachineState())
	return append(b, '\n')
}

// stateWatch is the watcher's snapshot writer, beside its tick, until ctx ends.
func stateWatch(ctx context.Context) {
	for {
		_ = writeStateSnapshot(currentMachineState())
		select {
		case <-ctx.Done():
			return
		case <-time.After(stateSnapshotEvery):
		}
	}
}
