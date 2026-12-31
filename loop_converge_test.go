package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// convergeRun is a single loop reviewed by claude and codex, whose replies come from reply.
func convergeRun(t *testing.T, reply func(engine, prompt string) string) (*loopRun, func(...string), *[]string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	repo, write := loopRepo(t)
	write("a.go", "package main\n\nvar alpha = \"first value here\"\n")
	r := testLoopRun(t, repo)
	r.Review = "claude,codex"
	_ = r.set(loopBaseline, "", "approved", nil)
	var mu sync.Mutex
	var prompts []string
	old := runReviewer
	t.Cleanup(func() { runReviewer = old })
	runReviewer = func(_ context.Context, e loopEngine, _ string, prompt string) (string, loopTokens, error) {
		mu.Lock()
		prompts = append(prompts, e.String()+"\x00"+prompt)
		mu.Unlock()
		return reply(e.String(), prompt), loopTokens{}, nil
	}
	loopBaselineRound(r)
	return r, write, &prompts
}

func runConvergeRound(t *testing.T, r *loopRun, n int) *loopRun {
	t.Helper()
	r, _ = loadLoopRun(r.ID)
	r.Round = n
	_ = r.set(loopChecking, "", "ready", nil)
	loopRunRound(r, n)
	r, _ = loadLoopRun(r.ID)
	return r
}

func blocker(file string, line int, quote, claim, extra string) string {
	return fmt.Sprintf(`{"findings":[{"priority":"P1","file":%q,"line":%d,"quote":%q,"claim":%q,"fix":"fix it"%s}],"verdict":"changes_required"}`, file, line, quote, claim, extra)
}

func isAgreement(prompt string) bool {
	return strings.Contains(prompt, "checking blockers another reviewer raised")
}

// A P1 only one reviewer raised, which the other does not agree blocks, is kept as P2 and the
// loop passes.
func TestOneSidedBlockerTheOtherRejectsIsNotBlocking(t *testing.T) {
	r, write, _ := convergeRun(t, func(engine, prompt string) string {
		switch {
		case isAgreement(prompt):
			return `{"findings":[],"answers":[{"id":"F1-1","status":"disagree","reason":"outside the brief"}],"verdict":"approve"}`
		case strings.HasPrefix(engine, "claude"):
			return blocker("a.go", 3, `var alpha = "first value here"`, "alpha could be swapped by another program", "")
		default:
			return approve
		}
	})
	write("export.go", "package main\n", "export.csv", "x\n")
	if r = runConvergeRound(t, r, 1); r.State != loopPRReady {
		t.Fatalf("state %s %q, want pr_ready", r.State, r.Note)
	}
	var fs []loopTracked
	readLoopJSON(r.ID, "findings-1.json", &fs)
	if len(fs) != 1 || fs[0].Priority != "P2" || !strings.Contains(fs[0].Downgraded, "outside the brief") {
		t.Errorf("findings = %+v", fs)
	}
}

// One the other reviewer agrees with still blocks; one both raised is not asked about.
func TestAgreedBlockerStillBlocks(t *testing.T) {
	asked := 0
	r, write, _ := convergeRun(t, func(engine, prompt string) string {
		if isAgreement(prompt) {
			asked++
			return `{"findings":[],"answers":[{"id":"F1-1","status":"agree"}],"verdict":"approve"}`
		}
		return blocker("a.go", 3, `var alpha = "first value here"`, "alpha is wrong", "")
	})
	write("export.go", "package main\n", "export.csv", "x\n")
	if r = runConvergeRound(t, r, 1); r.State != loopBuilding || !strings.Contains(r.Note, "1 open P1") {
		t.Fatalf("state %s %q, want building with 1 open P1", r.State, r.Note)
	}
	if asked != 0 {
		t.Errorf("a blocker both reviewers raised was sent for agreement %d times", asked)
	}
}

// A later review checks the fix: the earlier blocker answered fixed closes, and a new P1 outside
// the changes since the last review is lowered to P2, unless it quotes the brief.
func TestLaterReviewOnlyBlocksOnTheLastChange(t *testing.T) {
	r, write, prompts := convergeRun(t, func(engine, prompt string) string {
		if isAgreement(prompt) {
			return `{"findings":[],"answers":[{"id":"F1-1","status":"agree"}],"verdict":"approve"}`
		}
		if strings.Contains(prompt, "This is review 2") {
			return `{"findings":[{"priority":"P1","file":"main.go","line":3,"quote":"func main() {}","claim":"main does nothing","fix":"x"}],"answers":[{"id":"F1-1","status":"fixed"}],"verdict":"changes_required"}`
		}
		return blocker("a.go", 3, `var alpha = "first value here"`, "alpha is wrong", "")
	})
	write("export.go", "package main\n", "export.csv", "x\n")
	if r = runConvergeRound(t, r, 1); r.State != loopBuilding {
		t.Fatalf("round 1: %s %q", r.State, r.Note)
	}
	write("a.go", "package main\n\nvar alpha = \"fixed value here\"\n")
	if r = runConvergeRound(t, r, 2); r.State != loopPRReady {
		t.Fatalf("round 2: %s %q, want pr_ready", r.State, r.Note)
	}
	var fs []loopTracked
	readLoopJSON(r.ID, "findings-2.json", &fs)
	if len(fs) == 0 {
		t.Error("round 2 recorded no findings")
	}
	for _, f := range fs {
		if f.Priority != "P2" || !strings.Contains(f.Downgraded, "later review") {
			t.Errorf("round 2 finding not lowered: %+v", f)
		}
	}
	last := (*prompts)[len(*prompts)-1]
	if !strings.Contains(last, "Incremental diff since the last review") || !strings.Contains(last, "fixed value here") || !strings.Contains(last, "F1-1") {
		t.Errorf("the later review prompt lacks the incremental diff or the earlier blocker:\n%s", last)
	}
}

// A P1 still open after 3 reviews goes to the person as a decision instead of another round.
func TestBlockerOpenAfterThreeReviewsGoesToThePerson(t *testing.T) {
	r, write, _ := convergeRun(t, func(engine, prompt string) string {
		return blocker("a.go", 3, `var alpha = "first value here"`, "alpha is wrong", "")
	})
	write("export.go", "package main\n", "export.csv", "x\n")
	for n := 1; n <= 2; n++ {
		write(fmt.Sprintf("n%d.go", n), "package main\n")
		if r = runConvergeRound(t, r, n); r.State != loopBuilding {
			t.Fatalf("round %d: %s %q", n, r.State, r.Note)
		}
	}
	write("n3.go", "package main\n")
	if r = runConvergeRound(t, r, 3); r.State != loopAwaitYou || !strings.Contains(r.Note, "after 3 reviews") {
		t.Fatalf("round 3: %s %q, want awaiting_you after 3 reviews", r.State, r.Note)
	}
	var d loopTracked
	readLoopJSON(r.ID, "dispute.json", &d)
	if d.ID == "" || !strings.Contains(d.Dispute, "Still open after 3 reviews") {
		t.Errorf("dispute = %+v", d)
	}
}

// A reviewer's fourth P1 in one review is kept as P2.
func TestAtMostThreeBlockersPerReviewer(t *testing.T) {
	r, write, _ := convergeRun(t, func(engine, prompt string) string {
		if isAgreement(prompt) {
			return `{"findings":[],"answers":[],"verdict":"approve"}`
		}
		if !strings.HasPrefix(engine, "claude") {
			return approve
		}
		var fs []string
		for i := 1; i <= 4; i++ {
			fs = append(fs, fmt.Sprintf(`{"priority":"P1","file":"b.go","line":%d,"quote":"var b%d = 1000","claim":"b%d is wrong","fix":"x"}`, i, i, i))
		}
		return `{"findings":[` + strings.Join(fs, ",") + `],"verdict":"changes_required"}`
	})
	write("b.go", "var b1 = 1000\nvar b2 = 1000\nvar b3 = 1000\nvar b4 = 1000\n", "export.go", "package main\n", "export.csv", "x\n")
	runConvergeRound(t, r, 1)
	var fs []loopTracked
	readLoopJSON(r.ID, "findings-1.json", &fs)
	p1s, capped := 0, 0
	for _, f := range fs {
		if f.Priority == "P1" {
			p1s++
		}
		if strings.Contains(f.Downgraded, "3-blocker limit") {
			capped++
		}
	}
	if p1s != 3 || capped != 1 {
		t.Errorf("P1s %d, capped %d, want 3 and 1: %+v", p1s, capped, fs)
	}
}

func TestChangedLinesAndBriefQuote(t *testing.T) {
	diff := "--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,4 @@\n one\n-two\n+TWO\n+extra\n three\n"
	c := changedLines(diff)
	if !c["x.go"][2] || !c["x.go"][3] || c["x.go"][1] || c["x.go"][4] {
		t.Errorf("changed lines = %v", c)
	}
	if !inChange(loopFinding{File: "./x.go", Line: 6}, c) || inChange(loopFinding{File: "x.go", Line: 7}, c) {
		t.Error("inChange window is not 3 lines")
	}
	brief := "## Goal\nThe export   writes every\nrow to the file.\n"
	if !briefQuoted("The export writes every row to the file.", brief) || briefQuoted("The export writes half", brief) || briefQuoted("row", brief) {
		t.Error("brief quote check")
	}
}

// Fixed or not is decided across reviewers the same way in either order.
func TestCarriedIsOrderIndependent(t *testing.T) {
	prev := []loopTracked{{ID: "F1-1", loopFinding: loopFinding{File: "a.go", Line: 3}}}
	fixed := loopReview{Answers: []loopAnswer{{ID: "F1-1", Status: "fixed"}}}
	notFixed := loopReview{Answers: []loopAnswer{{ID: "f1-1", Status: "not_fixed"}}}
	if len(carried(prev, []loopReview{fixed, notFixed})) != 1 || len(carried(prev, []loopReview{notFixed, fixed})) != 1 {
		t.Error("a not_fixed answer did not keep the blocker open in both orders")
	}
	if len(carried(prev, []loopReview{fixed, fixed})) != 0 || len(carried(prev, []loopReview{{}, {}})) != 0 {
		t.Error("a blocker answered fixed, or not mentioned, stayed open")
	}
	again := loopReview{Findings: []loopFinding{{Priority: "P1", File: "a.go", Line: 5}}}
	if len(carried(prev, []loopReview{fixed, again})) != 1 {
		t.Error("a blocker raised again at the same place was closed")
	}
}

// A new P1 in a later review that quotes the brief exactly still blocks; a made-up quote does not.
func TestLaterBlockerQuotingTheBriefStillBlocks(t *testing.T) {
	for _, tc := range []struct {
		quote string
		want  string
	}{{"The JSON API stays as it is.", loopBuilding}, {"The JSON API must be rewritten.", loopPRReady}} {
		r, write, _ := convergeRun(t, func(engine, prompt string) string {
			if isAgreement(prompt) {
				return `{"findings":[],"answers":[{"id":"F1-1","status":"agree"},{"id":"F2-1","status":"agree"}],"verdict":"approve"}`
			}
			if strings.Contains(prompt, "This is review 2") {
				return blocker("main.go", 3, "func main() {}", "the JSON API changed", fmt.Sprintf(`,"brief_quote":%q`, tc.quote))
			}
			return blocker("a.go", 3, `var alpha = "first value here"`, "alpha is wrong", "")
		})
		write("export.go", "package main\n", "export.csv", "x\n")
		runConvergeRound(t, r, 1)
		write("a.go", "package main\n\nvar alpha = \"fixed value here\"\n")
		if r = runConvergeRound(t, r, 2); r.State != tc.want {
			t.Errorf("brief quote %q: state %s %q, want %s", tc.quote, r.State, r.Note, tc.want)
		}
	}
}
