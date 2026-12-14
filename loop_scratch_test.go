package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func scratchRun(t *testing.T, state string, at time.Time) *loopRun {
	t.Helper()
	r := &loopRun{ID: newLoopID(), Repo: t.TempDir(), State: state, Revision: 1, Created: at}
	_ = os.MkdirAll(loopDir(r.ID), 0o700)
	if err := r.save(loopEvent{At: at, Type: "x", State: state}); err != nil {
		t.Fatal(err)
	}
	return r
}

// A loop's folder stays while it runs and for a day after it fails, and goes when it passes, is
// stopped or is deleted.
func TestScratchFollowsItsLoop(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		state string
		after time.Duration
		gone  bool
	}{
		{loopBuilding, 100 * time.Hour, false}, {loopPaused, 100 * time.Hour, false},
		{loopFailed, 2 * time.Hour, false}, {loopFailed, 25 * time.Hour, true},
		{loopPRReady, 2 * time.Minute, true}, {loopStopped, 2 * time.Minute, true}, {"deleted", 2 * time.Minute, true},
	} {
		t.Setenv("HOME", t.TempDir())
		state := c.state
		if state == "deleted" {
			state = loopBuilding
		}
		r := scratchRun(t, state, now)
		dir, err := loopScratch(r)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := loopScratch(r); err != nil || again != dir {
			t.Fatalf("second use: %q %v", again, err)
		}
		// Go's module cache is read-only, and a link must be removed without touching its target.
		ro := filepath.Join(dir, "mod", "pkg")
		_ = os.MkdirAll(ro, 0o700)
		_ = os.WriteFile(filepath.Join(ro, "f"), nil, 0o400)
		_ = os.Chmod(ro, 0o500)
		kept := filepath.Join(t.TempDir(), "kept")
		_ = os.WriteFile(kept, []byte("x"), 0o600)
		_ = os.Symlink(filepath.Dir(kept), filepath.Join(dir, "link"))
		if c.state == "deleted" {
			_ = os.RemoveAll(loopDir(r.ID))
		}
		sweepScratch(now.Add(c.after))
		var health storageHealth
		if err := readJobsJSON(scratchHealthPath(), &health); err != nil || health.Last == "" || health.Failed != 0 || (health.Removed == 1) != c.gone || health.Kept+health.Removed != 1 {
			t.Errorf("unexpected cleanup report %+v: %v", health, err)
		}
		if _, err := os.Lstat(dir); os.IsNotExist(err) != c.gone {
			t.Errorf("%s after %s: gone %v, want %v", c.state, c.after, os.IsNotExist(err), c.gone)
		}
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s: the link's target was deleted", c.state)
		}
		_ = os.Chmod(ro, 0o700)
	}
}

// A builder still running keeps its folder, whatever the run's record says.
func TestScratchKeptWhileAContractorRuns(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := scratchRun(t, loopStopped, time.Now())
	dir, err := loopScratch(r)
	if err != nil {
		t.Fatal(err)
	}
	c := &contractor{ID: "aa0000000000a1", Loop: r.ID, Role: "builder", State: "running", Started: time.Now()}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	sweepScratch(time.Now().Add(time.Hour))
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("a running builder lost its folder")
	}
}

// Only the folder that was recorded is deleted: not a replacement, a link, or one with no record.
func TestScratchDeletesOnlyWhatWasRecorded(t *testing.T) {
	later := time.Now().Add(time.Hour)
	for _, swap := range []string{"replaced", "link", "unrecorded"} {
		t.Setenv("HOME", t.TempDir())
		r := scratchRun(t, loopStopped, time.Now())
		dir, err := loopScratch(r)
		if err != nil {
			t.Fatal(err)
		}
		mine := filepath.Join(t.TempDir(), "mine")
		_ = os.MkdirAll(mine, 0o700)
		switch swap {
		case "replaced":
			_ = os.Rename(dir, dir+".old") // kept, so its inode is not reused
			_ = os.Mkdir(dir, 0o700)
		case "link":
			_ = os.Remove(dir)
			_ = os.Symlink(mine, dir)
		case "unrecorded":
			_ = os.RemoveAll(scratchRecords())
			if _, err := loopScratch(r); err == nil {
				t.Error("a folder with no record was taken over")
			}
		}
		sweepScratch(later)
		if _, err := os.Lstat(dir); err != nil {
			t.Errorf("%s: deleted", swap)
		}
		if _, err := os.Stat(mine); err != nil {
			t.Errorf("%s: the target was deleted", swap)
		}
	}
}

// A crashed process's folder goes once it is old; a live one's never does; release clears both.
func TestScratchOfAProcess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	dir, release, err := newScratch("ptln-x-*", "")
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Hour)
	sweepScratch(later)
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("a live process lost its folder")
	}
	files, _ := filepath.Glob(filepath.Join(scratchRecords(), "*.json"))
	b, _ := os.ReadFile(files[0])
	var rec scratchRecord
	_ = json.Unmarshal(b, &rec)
	rec.PID = 1 << 30
	b, _ = json.Marshal(rec)
	_ = os.WriteFile(files[0], b, 0o600)
	sweepScratch(time.Now().Add(time.Hour))
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("deleted before a container it started could have ended")
	}
	sweepScratch(later)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("a crashed process's folder was kept")
	}
	_, release2, _ := newScratch("ptln-x-*", "")
	release2()
	release()
	if files, _ := filepath.Glob(filepath.Join(scratchRecords(), "*")); len(files) != 0 {
		t.Fatalf("records left: %v", files)
	}
}

// A build waits for space and says so, then carries on; a stopped loop does not wait.
func TestWaitForDisk(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	oldFree, oldPoll := freeGB, loopDiskPoll
	defer func() { freeGB, loopDiskPoll = oldFree, oldPoll }()
	loopDiskPoll = time.Millisecond
	r := scratchRun(t, loopBuilding, time.Now())
	r.Note = "building"
	_ = r.save(loopEvent{Type: "x"})
	n := 0
	freeGB = func(string) (float64, error) {
		if n++; n < 3 {
			return 4, nil
		}
		return 40, nil
	}
	var out bytes.Buffer
	if !waitForDisk(r, &out) || !strings.Contains(out.String(), "4 GB free") {
		t.Fatalf("waited: %q", out.String())
	}
	if cur, _ := loadLoopRun(r.ID); cur.Note != "building" {
		t.Fatalf("note after the wait: %q", cur.Note)
	}
	freeGB = func(string) (float64, error) { return 1, nil }
	_ = withRunLock(r.ID, func(cur *loopRun) error { return cur.set(loopStopped, "stopped", "stopped", nil) })
	if waitForDisk(r, &out) {
		t.Fatal("a stopped loop went on")
	}
}

func TestLoopDiskSpaceChecksCacheAndEmptyNote(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := scratchRun(t, loopBuilding, time.Now())
	oldFree, oldPoll := freeGB, loopDiskPoll
	defer func() { freeGB = oldFree; loopDiskPoll = oldPoll }()
	loopDiskPoll = time.Millisecond
	low := true
	freeGB = func(path string) (float64, error) {
		if path != r.Repo && low {
			low = false
			return 2, nil
		}
		return 55, nil
	}
	var out bytes.Buffer
	if !waitForDisk(r, &out) || !strings.Contains(out.String(), "2 GB free") {
		t.Fatal(out.String())
	}
	if cur, _ := loadLoopRun(r.ID); cur.Note != "" {
		t.Fatal("stale warning after recovery")
	}
}
