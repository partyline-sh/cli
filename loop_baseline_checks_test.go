package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoopBaselineOnlyPublishesCompletedResults(t *testing.T) {
	for _, name := range []string{"pass", "infra", "timeout", "incomplete", "stale", "unmeasured", "blocked env", "dirty after"} {
		t.Run(name, func(t *testing.T) {
			r, calls := baselineFixture(t)
			path := baselineCachePath(r)
			runner := containerCheckRunner
			containerCheckRunner = func(root, image, network string, cmds []string, log string) loopCheckRound {
				res := runner(root, image, network, cmds, log)
				switch name {
				case "pass":
					res.Checks[0].Exit = 0
				case "infra":
					res.Checks[0].Infra = true
				case "timeout":
					res.Checks[0].Exit = -1
				case "incomplete":
					res.Checks = nil
				case "stale":
					res.Stale = true
				case "unmeasured":
					res.Tree = ""
				case "blocked env":
					res.Checks[0].Tail = "direnv: error .envrc is blocked"
				case "dirty after":
					if err := os.WriteFile(filepath.Join(root, "extra"), []byte("changed"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return res
			}
			runLoopBaselineChecks(r, time.Now())
			if name == "pass" {
				if res := runLoopBaselineChecks(r, time.Now()); res.ReusedFrom != r.ID || *calls != 1 {
					t.Fatalf("pass not reused: %+v, calls %d", res, *calls)
				}
			} else if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("invalid baseline published: %v", err)
			}
		})
	}
}

func TestLoopChecksRemainSequentialAndRecordRoundWallTime(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("SHELL", "/bin/sh")
	repo, write := loopRepo(t)
	write("secret.env", "stale\n") // ignored output: does not make the measured tree stale
	r := testLoopRun(t, repo)
	r.Checks = []string{"sleep 1; printf fresh > secret.env", `test "$(cat secret.env)" = fresh`}
	r.Round = 1
	if err := r.set(loopChecking, "", "ready", nil); err != nil {
		t.Fatal(err)
	}
	loopRunRound(r, 1)
	// The fixture's acceptance check fails before review; no model is called.
	var res loopCheckRound
	readLoopJSON(r.ID, "checks-1.json", &res)
	if res.Stale || len(res.Checks) != 3 {
		t.Fatalf("round: %+v", res)
	}
	for i, cmd := range r.Checks {
		if res.Checks[i].Cmd != cmd || res.Checks[i].Exit != 0 {
			t.Fatalf("check %d did not see fresh producer output: %+v", i, res.Checks[i])
		}
	}
	if res.Checks[0].Seconds < 1 || res.WallMS < 1000 {
		t.Fatalf("elapsed times missing: %+v", res)
	}
	b, err := os.ReadFile(loopFile(r.ID, "checks-1.json"))
	if err != nil || strings.Count(string(b), `"seconds"`) != 3 || !strings.Contains(string(b), `"wall_ms"`) {
		t.Fatalf("timing record: %s, %v", b, err)
	}
}

func TestLoopBaselineReusesAcrossRepositoryAliases(t *testing.T) {
	r, calls := baselineFixture(t)
	runLoopBaselineChecks(r, time.Now())
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(r.Repo, alias); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	if _, err := gitLoop(r.Repo, "worktree", "add", "--detach", linked, r.Base); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{alias, linked} {
		copy := *r
		copy.Repo = repo
		if res := runLoopBaselineChecks(&copy, time.Now()); res.ReusedFrom != r.ID || *calls != 1 {
			t.Fatalf("same repository at %s missed cache: %+v, calls %d", repo, res, *calls)
		}
	}
}
