package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

// Saved sessions a boundary refused when they were to be started. The saved set is rewritten
// from the live panes, so a refused session would drop out of it; these keys are what keeps it.
// A session the person closed is never here, so a boundaries file that cannot be read (which
// refuses everything) does not bring every closed session back once it is fixed.

func heldPath() string { return filepath.Join(stateDir(), "boundary-held.json") }

func heldSessions() []string {
	var keys []string
	if b, err := os.ReadFile(heldPath()); err == nil {
		_ = json.Unmarshal(b, &keys)
	}
	return keys
}

// holdSession records that key was refused at launch; release takes it off again.
func holdSession(key string) {
	if keys := heldSessions(); key != "" && !slices.Contains(keys, key) {
		writeHeld(append(keys, key))
	}
}

func releaseSession(key string) {
	if keys := heldSessions(); slices.Contains(keys, key) {
		writeHeld(slices.DeleteFunc(keys, func(k string) bool { return k == key }))
	}
}

func writeHeld(keys []string) {
	if b, err := json.Marshal(keys); err == nil {
		_ = relayPrivateFile(heldPath(), b)
	}
}

// launchSource carries the repository a reviewer's or a background run's copy was made from, so
// the boundary is asked about the repository itself and not only about the copy.
type launchSource struct{}

func withLaunchSource(ctx context.Context, repo string) context.Context {
	return context.WithValue(ctx, launchSource{}, repo)
}

func launchSourceOf(ctx context.Context) string {
	repo, _ := ctx.Value(launchSource{}).(string)
	return repo
}
