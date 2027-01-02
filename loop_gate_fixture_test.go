package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Fixtures for the approval screens: runs and batches with fixed ids in a repository named
// billing-api, so the goldens do not change from one run to the next. Each writes only under the
// test's HOME.

const gateFixtureBrief = `# CSV export
## Goal
Export tickets as CSV.
## Decisions
CSV, not XLSX: the users open it in Numbers.
## Constraints
The JSON API stays as it is.
## Out of scope
Scheduling.
## Acceptance
- run: test -f export.csv
## Verification
The run line proves the file is produced.
## Unknowns
None.
`

func gateFixtureRun(t *testing.T, id, state string, round int) *loopRun {
	t.Helper()
	r := &loopRun{ID: id, Repo: filepath.Join(os.Getenv("HOME"), "work", "billing-api"), Session: []string{"pane:%7"},
		Checks: []string{"go test ./...", "make lint"}, Review: "claude,codex", Created: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Revision: 1, Round: round}
	if err := os.MkdirAll(loopDir(id), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loopFile(id, "brief-1.md"), []byte(gateFixtureBrief), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.set(state, "fixture", "test", nil); err != nil {
		t.Fatal(err)
	}
	return r
}

func gateFixtureFinding(id, engine, dispute string) loopTracked {
	return loopTracked{ID: id, Engine: engine, Dispute: dispute, loopFinding: loopFinding{Priority: "P1", File: "export/csv.go", Line: 42,
		Quote: "w.Write(row)", Claim: "The error from w.Write is dropped, so a full disk produces a truncated file that looks complete.",
		Fix: "return the error from Write", Trigger: "a disk that fills during export", Expected: "the export fails", Observed: "a short file"}}
}

// gateFixtureDispute is a run whose builder disputed a finding, at round.
func gateFixtureDispute(t *testing.T, id string, round int) *loopRun {
	r := gateFixtureRun(t, id, loopAwaitYou, round)
	writeLoopJSON(id, "dispute.json", gateFixtureFinding(fmt.Sprintf("F%d-1", round), "codex", "The caller checks the file size after export, so a short file is reported there."))
	return r
}

// gateFixtureStillOpen is a finding askAtLimit put to the person after three reviews: round 2
// failed its checks and was not reviewed, a reviewer agreed it blocks, and the builder disputed it
// in its last report.
func gateFixtureStillOpen(t *testing.T, id string) *loopRun {
	r := gateFixtureRun(t, id, loopAwaitYou, 4)
	f := gateFixtureFinding("F3-1", "codex", fmt.Sprintf("Still open after %d reviews, and the reviewers agree it blocks. Fix it with one more round, or dismiss it.", loopMaxReviews))
	minor := f
	minor.ID, minor.Priority = "F1-3", "P2"
	writeLoopJSON(id, "findings-1.json", []loopTracked{f, f, minor})
	writeLoopJSON(id, "check-failures-2.json", []loopCheck{{Cmd: "make lint", Exit: 1}})
	writeLoopJSON(id, "findings-3.json", []loopTracked{f})
	writeLoopJSON(id, "findings-4.json", []loopTracked{f})
	writeLoopJSON(id, "review-a3-2-claude.json", loopReview{Engine: "claude", Answers: []loopAnswer{{ID: "F3-1", Status: "agree", Reason: "it truncates"}}})
	_ = os.WriteFile(loopFile(id, "ready-4.md"), []byte("# Report\n## Disputes\n- F3-1: the size check after export catches a short file\n"), 0o600)
	writeLoopJSON(id, "dispute.json", f)
	_ = r.save(loopEvent{Type: "review_limit", State: loopAwaitYou})
	return r
}

// gateFixtureBatch is a batch of three steps waiting for approval at revision rev, with one
// batch-findings file per read: reads[i] blocking findings at revision i+1. disputed adds a finding
// the session disputes; edited makes the shown revision a person's edit.
func gateFixtureBatch(t *testing.T, id, batch string, rev int, reads map[int]int, disputed, edited bool) *loopRun {
	t.Helper()
	b := &loopBatch{ID: batch, Runs: []string{id}, Created: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	for _, step := range []string{"Parse the export flags", "Write rows as CSV", "Document the export"} {
		b.Briefs = append(b.Briefs, "# "+step+"\n## Goal\n"+step+".\n")
	}
	if disputed {
		b.Disputed = []loopTracked{gateFixtureFinding("B1-1", "claude", "step 3 does not need step 2")}
	}
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	r := gateFixtureRun(t, id, loopAwaiting, 0)
	r.Batch, r.Step, r.Revision = batch, 1, rev
	for n, p1 := range reads {
		var found []loopTracked
		for i := 0; i < p1; i++ {
			f := gateFixtureFinding(fmt.Sprintf("B%d-%d", n, i+1), "claude", "")
			found = append(found, f)
		}
		writeLoopJSON(id, fmt.Sprintf("batch-findings-%d.json", n), found)
	}
	review := "No open P1."
	if p1 := reads[rev]; p1 > 0 {
		review = fmt.Sprintf("%d open P1 after %d reads.", p1, loopMaxBatchReads)
	}
	if edited {
		review = "Edited by the person; awaiting approval."
	}
	for n := 1; n <= rev; n++ {
		_ = os.WriteFile(loopFile(id, fmt.Sprintf("brief-%d.md", n)), []byte(batchDocument(b, review)), 0o600)
	}
	if err := r.set(loopAwaiting, "batch waiting", "test", nil); err != nil {
		t.Fatal(err)
	}
	return r
}

// gateFixtureDeferred is the run after a batch's last step that puts its deferred findings to the
// person; the arbiter was not sure about the first and leaned to fix. ended marks the batch failed
// (it ended early); more leaves a second deferred finding waiting.
func gateFixtureDeferred(t *testing.T, id, batch string, ended, more bool) *loopRun {
	t.Helper()
	f := gateFixtureFinding("F1-1", "codex", "the size check catches it")
	listed := f
	listed.ID, listed.Decision = "S2-F1-1", "deferred"
	b := &loopBatch{ID: batch, Briefs: []string{"# One\n", "# Two\n"}, Hashes: []string{"a", "b"}, Runs: []string{"c0c0c0", "c1c1c1"}, Deferral: id, Failed: ended,
		Deferred:   []loopTracked{listed},
		Arbitrated: []loopArbitration{{Step: 2, Finding: f, Confidence: 0.62, Bar: arbiterBar, Leaning: "fix", Reason: "the size check runs only in the CLI", Engine: "claude"}}}
	if more {
		second := listed
		second.ID = "S2-F1-2"
		b.Deferred = append(b.Deferred, second)
	}
	if err := b.save(); err != nil {
		t.Fatal(err)
	}
	r := gateFixtureRun(t, id, loopAwaitYou, 0)
	r.Batch, r.Step = batch, 3
	_ = r.save(loopEvent{Type: "test"})
	writeLoopJSON(id, "dispute.json", listed)
	return r
}

// gateFixtureStopped is a run that failed after its one stall restart; with standing, a batch step
// whose batch keeps an arbiter dismissal the person can reverse.
func gateFixtureStopped(t *testing.T, id, batch string) *loopRun {
	t.Helper()
	r := gateFixtureRun(t, id, loopBuilding, 3)
	if batch != "" {
		f := gateFixtureFinding("F2-1", "codex", "the size check catches it")
		b := &loopBatch{ID: batch, Briefs: []string{"# One\n", "# Two\n"}, Hashes: []string{"a", "b"}, Runs: []string{"c0c0c0", id}, Failed: true,
			Arbitrated: []loopArbitration{{Step: 1, Finding: f, Decision: "dismiss", Confidence: 0.91, Bar: arbiterBar, Reason: "the size check runs on every export", Engine: "claude"}}}
		if err := b.save(); err != nil {
			t.Fatal(err)
		}
		r.Batch, r.Step = batch, 2
	}
	if err := r.set(loopFailed, "building: no builder process and no events or output for 20 minutes", "failed", map[string]any{"reason": "stalled"}); err != nil {
		t.Fatal(err)
	}
	return r
}
