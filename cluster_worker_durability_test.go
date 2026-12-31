package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPersistClusterJobIntent(t *testing.T) {
	for _, fail := range []string{"", "attempt", "assignment"} {
		t.Run("fail_"+fail, func(t *testing.T) {
			dir := t.TempDir()
			attempts := filepath.Join(dir, "attempts")
			attempt := filepath.Join(attempts, "slot.json")
			assignment := filepath.Join(dir, "assignment.json")
			journal := clusterJournal{RunID: "run"}
			injected := errors.New("directory sync failed")
			var synced []string
			syncDir := func(path string) error {
				synced = append(synced, path)
				file, stage := attempt, "attempt"
				if path == dir {
					file, stage = assignment, "assignment"
				}
				var saved clusterJournal
				if err := readJobsJSON(file, &saved); err != nil || saved.RunID != journal.RunID {
					t.Fatalf("journal missing at %s sync: %v", stage, err)
				}
				if stage == fail {
					return injected
				}
				return syncClusterDir(path)
			}
			err := persistClusterJobIntent(attempt, assignment, journal, syncDir)
			if fail == "" && err != nil || fail != "" && !errors.Is(err, injected) {
				t.Fatalf("persist returned %v", err)
			}
			want := []string{attempts, dir}
			if fail == "attempt" {
				want = want[:1]
				if _, err := os.Stat(assignment); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("assignment published before attempt sync: %v", err)
				}
			}
			if !reflect.DeepEqual(synced, want) {
				t.Errorf("sync order %v, want %v", synced, want)
			}
		})
	}
}
