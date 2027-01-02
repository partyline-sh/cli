package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func baselineFixture(t *testing.T) (*loopRun, *int) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	repo, _ := loopRepo(t)
	r := testLoopRun(t, repo)
	r.Base, _ = gitLoop(repo, "rev-parse", "HEAD")
	r.Config = &loopConfig{ChecksContainer: "test:1"}
	r.Checks = []string{"check"}
	calls := 0
	old := containerCheckRunner
	t.Cleanup(func() { containerCheckRunner = old })
	containerCheckRunner = func(root, image, network string, cmds []string, log string) loopCheckRound {
		calls++
		tree, err := workTreeID(root)
		if err != nil {
			t.Fatal(err)
		}
		out := loopCheckRound{Tree: tree}
		for _, cmd := range cmds {
			out.Checks = append(out.Checks, loopCheck{Cmd: cmd, Exit: 2, Seconds: 3, Tail: "failed"})
		}
		return out
	}
	return r, &calls
}

func baselineCachePath(r *loopRun) string {
	return filepath.Join(loopsDir(), "baselines", loopBaselineKey(r)+".json")
}

func TestLoopBaselineReuseFailedAndExpired(t *testing.T) {
	r, calls := baselineFixture(t)
	if err := r.set(loopBaseline, "", "approved", nil); err != nil {
		t.Fatal(err)
	}
	loopBaselineRound(r)
	var original loopCheckRound
	readLoopJSON(r.ID, "baseline.json", &original)
	if *calls != 1 || len(original.Checks) != 1 || original.Checks[0].Exit != 2 {
		t.Fatalf("first baseline: %+v, calls %d", original, *calls)
	}
	path := baselineCachePath(r)
	var cached loopBaselineCache
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &cached) != nil {
		t.Fatalf("cache: %s, %v", b, err)
	}
	cached.At = time.Now().Add(-2 * time.Hour)
	writeBaselineCache(path, cached)
	next := testLoopRun(t, r.Repo)
	next.Base, next.Config, next.Checks = r.Base, r.Config, r.Checks
	if err := next.set(loopBaseline, "", "approved", nil); err != nil {
		t.Fatal(err)
	}
	loopBaselineRound(next)
	var reused loopCheckRound
	readLoopJSON(next.ID, "baseline.json", &reused)
	note := "baseline reused from loop " + r.ID
	if *calls != 1 || reused.ReusedFrom != r.ID || reused.Note != note || !reflect.DeepEqual(reused.Checks, original.Checks) {
		t.Fatalf("second baseline: %+v, calls %d", reused, *calls)
	}
	events, _ := os.ReadFile(loopFile(next.ID, "events.jsonl"))
	if !strings.Contains(string(events), note) {
		t.Fatalf("reuse event missing: %s", events)
	}
	// Reuse must not extend the lifetime or replace the source loop.
	b, _ = os.ReadFile(path)
	var after loopBaselineCache
	if err := json.Unmarshal(b, &after); err != nil || !after.At.Equal(cached.At) || after.Loop != r.ID {
		t.Fatalf("reuse refreshed cache: %+v, %v", after, err)
	}
	cached.At = time.Now().Add(-25 * time.Hour)
	writeBaselineCache(path, cached)
	if res := runLoopBaselineChecks(next, time.Now()); res.ReusedFrom != "" || *calls != 2 {
		t.Fatalf("expired baseline reused: %+v, calls %d", res, *calls)
	}
}

func TestLoopBaselineKeyInputs(t *testing.T) {
	r, _ := baselineFixture(t)
	r.Checks = []string{"check", "second"}
	key := loopBaselineKey(r)
	if key == "" {
		t.Fatal("clean fixture has no cache key")
	}
	for _, tc := range []struct {
		name   string
		change func(*loopRun)
	}{
		{"command", func(r *loopRun) { r.Checks = []string{"other"} }},
		{"command order", func(r *loopRun) { r.Checks = []string{"second", "check"} }},
		{"base", func(r *loopRun) { r.Base = "other" }},
		{"image", func(r *loopRun) { r.Config.ChecksContainer = "test:2" }},
		{"network", func(r *loopRun) { r.Config.ChecksNetwork = "internal" }},
		{"environment", func(r *loopRun) { r.Config = nil }},
		{"repository", func(r *loopRun) { r.Repo, _ = loopRepo(t); r.Base, _ = gitLoop(r.Repo, "rev-parse", "HEAD") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := *r
			config := *r.Config
			copy.Config = &config
			tc.change(&copy)
			if loopBaselineKey(&copy) == key {
				t.Fatal("changed input retained cache key")
			}
		})
	}
	r.Config = nil
	session := loopBaselineKey(r)
	r.Batch = "batch"
	if loopBaselineKey(r) == session {
		t.Fatal("host builder and host session share a key")
	}
	r.Config = &loopConfig{ChecksContainer: "test:1"}
	if loopBaselineKey(r) != key {
		t.Fatal("container runner should take precedence over batch host runner")
	}
	if _, err := gitLoop(r.Repo, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "next"); err != nil {
		t.Fatal(err)
	}
	r.Base, _ = gitLoop(r.Repo, "rev-parse", "HEAD")
	if next := loopBaselineKey(r); next == "" || next == key {
		t.Fatal("new approved commit did not get a distinct cache key")
	}
}

func TestLoopBaselineDirtyTreeCannotReuseOrPublish(t *testing.T) {
	for _, name := range []string{"untracked", "tracked", "staged", "snapshot excluded"} {
		t.Run(name, func(t *testing.T) {
			r, calls := baselineFixture(t)
			runLoopBaselineChecks(r, time.Now())
			path := baselineCachePath(r)
			before, _ := os.ReadFile(path)
			file := "extra"
			if name == "tracked" || name == "staged" {
				file = "main.go"
			}
			if name == "snapshot excluded" {
				file = "memory/committed.md"
			}
			if err := os.WriteFile(filepath.Join(r.Repo, file), []byte("changed"), 0o600); err != nil {
				t.Fatal(err)
			}
			if name == "staged" {
				if _, err := gitLoop(r.Repo, "add", file); err != nil {
					t.Fatal(err)
				}
			}
			res := runLoopBaselineChecks(r, time.Now())
			if res.ReusedFrom != "" || *calls != 2 {
				t.Fatalf("dirty reuse: %+v, calls %d", res, *calls)
			}
			after, _ := os.ReadFile(path)
			if string(before) != string(after) {
				t.Fatal("dirty baseline published")
			}
			events, _ := os.ReadFile(loopFile(r.ID, "events.jsonl"))
			if strings.Contains(string(events), "baseline_reused") {
				t.Fatal("dirty tree emitted reuse event")
			}
		})
	}
}

func TestLoopBaselineCacheRejectsInvalidResults(t *testing.T) {
	for _, name := range []string{"stale", "infra", "incomplete", "timeout", "wrong command", "wrong tree", "future", "24 hours", "corrupt"} {
		t.Run(name, func(t *testing.T) {
			r, calls := baselineFixture(t)
			res := runLoopBaselineChecks(r, time.Now())
			now := time.Now()
			cached := loopBaselineCache{Loop: r.ID, At: now.Add(-time.Hour), Result: res}
			switch name {
			case "stale":
				cached.Result.Stale = true
			case "infra":
				cached.Result.Checks[0].Infra = true
			case "incomplete":
				cached.Result.Checks = nil
			case "timeout":
				cached.Result.Checks[0].Exit = -1
			case "wrong command":
				cached.Result.Checks[0].Cmd = "other"
			case "wrong tree":
				cached.Result.Tree = "other"
			case "future":
				cached.At = now.Add(time.Hour)
			case "24 hours":
				cached.At = now.Add(-24 * time.Hour)
			}
			path := baselineCachePath(r)
			writeBaselineCache(path, cached)
			if name == "corrupt" {
				if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := runLoopBaselineChecks(r, now); got.ReusedFrom != "" || *calls != 2 {
				t.Fatalf("invalid reuse: %+v, calls %d", got, *calls)
			}
		})
	}
}
