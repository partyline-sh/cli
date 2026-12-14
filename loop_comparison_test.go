package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

// Copied unchanged into the baseline by scripts/compare-loop. The model is a
// deterministic double, while the checkout, checks, snapshots and state are real.
func TestLoopComparison(t *testing.T) {
	if os.Getenv("PTLN_COMPARE_FIXTURE") != "yes" {
		t.Skip("run scripts/compare-loop")
	}
	old := runReviewerContractor
	defer func() { runReviewerContractor = old }()
	for _, scenario := range []string{"pass", "bad-citation", "missing-output"} {
		t.Run(scenario, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			repo, write := loopRepo(t)
			r := testLoopRun(t, repo)
			r.Base, _ = gitLoop(repo, "rev-parse", "HEAD")
			write("export.go", "package main\n")
			if scenario != "missing-output" {
				write("export.csv", "number\n1\n")
			}
			calls := 0
			runReviewerContractor = func(context.Context, reviewAt, loopEngine, string, string) (string, loopTokens, error) {
				calls++
				if scenario == "bad-citation" && calls == 1 {
					return p1("export.go", "a nonexistent citation"), loopTokens{}, nil
				}
				return approve, loopTokens{}, nil
			}
			r.Round = 1
			if err := r.set(loopChecking, "", "ready", nil); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			loopRunRound(r, 1)
			elapsed := time.Since(start)
			r, err := loadLoopRun(r.ID)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Printf("MEASURE %s %d %d %s\n", scenario, elapsed.Milliseconds(), calls, r.State)
			if scenario == "pass" && r.State != loopPRReady || scenario == "missing-output" && r.State == loopPRReady {
				t.Fatal("unexpected verdict")
			}
		})
	}
}
