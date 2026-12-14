package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// The tray asks `ptln state` every few seconds, and working the state out reads every pane of the
// tmux server and every engine's history. So the background watcher works it out when something
// it shows changed (state_inputs.go) and leaves it in ~/.partyline/state.json; `ptln state` prints
// that file while it is fresh, and the tray reads it only when it changes. With no watcher
// (Partyline not running) `ptln state` works it out once itself, and the tray asks no more often
// than every 30 seconds.

// stateSnapshotFresh is how long a snapshot is printed as it stands; stateSnapshotRefresh, the
// longest the watcher goes without writing one, is well inside it.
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
	var key string
	var watch []string
	var last time.Time
	for {
		now := time.Now()
		k := stateInputs(watch)
		if last.IsZero() || now.Sub(last) >= stateSnapshotRefresh || k != key && now.Sub(last) >= stateSnapshotMinGap {
			ms, w := currentMachineStateWatched()
			_ = writeStateSnapshot(ms)
			// The key read before the state was worked out, so that a change made while it was
			// is one at the next look; when the sessions shown were read from other files, the
			// key of those.
			key, last = k, now
			if !slices.Equal(w, watch) {
				key, watch = stateInputs(w), w
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(stateSnapshotPoll):
		}
	}
}
