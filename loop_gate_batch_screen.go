package main

import (
	"fmt"
	"os"
	"strings"
)

// The approve-a-batch screen: what the reviewers' reads of the briefs found, and approve marked
// "reviewers found nothing open" only when the last completed read was of the briefs shown and it
// left nothing open or disputed.

// batchRead is one read of a batch's briefs: the revision read and its blocking findings.
type batchRead struct {
	revision, p1 int
}

// batchReads is every read on record, oldest first: batch-findings-N.json is written once per
// completed read, for the revision it read.
func batchReads(r *loopRun) []batchRead {
	var out []batchRead
	for n := 1; n <= r.Revision; n++ {
		var found []loopTracked
		if !loopFileExists(r.ID, fmt.Sprintf("batch-findings-%d.json", n)) {
			continue
		}
		readLoopJSON(r.ID, fmt.Sprintf("batch-findings-%d.json", n), &found)
		p1 := 0
		for _, t := range found {
			if t.Priority == "P1" && t.Dropped == "" {
				p1++
			}
		}
		out = append(out, batchRead{n, p1})
	}
	return out
}

func approveBatchScreen(r *loopRun, in gateInfo) *gateScreen {
	b, _ := loadBatch(r.Batch)
	steps := 0
	if b != nil {
		steps = len(b.Briefs)
	}
	// The disputes approving dismisses are the ones in the document being approved (batchDocument).
	disputed := strings.Count(mdSections(latestBrief(r))["disputed by the session"], "the session says:")
	s := &gateScreen{Run: r.ID, Kind: "approve-batch", Status: "needs you", Revision: r.Revision,
		Where:   fmt.Sprintf("%s · batch %s · %d steps", termSafe(repoLabel(r.Repo)), termSafe(r.Batch), steps),
		Heading: fmt.Sprintf("Ready to build: %d steps for %s.", steps, termSafe(repoLabel(r.Repo)))}
	reads := batchReads(r)
	happened := batchHistory(reads, r.Revision)
	open := 0
	current := len(reads) > 0 && reads[len(reads)-1].revision == r.Revision
	if current {
		open = reads[len(reads)-1].p1
	}
	if disputed > 0 {
		happened = append(happened, gateLine{Warn: true, Text: fmt.Sprintf("The session disputes %d finding(s); approving dismisses them (v shows them).", disputed)})
	}
	happened = append(happened, standingLines(r)...)
	s.Sections = []gateSection{
		{Title: gateWhatHappened, Lines: happened},
		{Title: gateWhyYou, Lines: []gateLine{{Text: "Nothing runs until you approve. If you do nothing, the batch waits here."}}},
		{Title: gateWhatRuns, Lines: whatRuns(r, in, true)},
	}
	line := "Starts step 1 now; the steps run one after another without stopping, each checked and reviewed. Disputed findings wait for you; a failed step stops the batch."
	if open > 0 {
		line += fmt.Sprintf(" Approving accepts the %d open blocking problem(s).", open)
	}
	if disputed > 0 {
		line += fmt.Sprintf(" Approving dismisses the %d disputed finding(s).", disputed)
	}
	approve := gateChoice{Key: "a", Action: "approve", Label: "Approve the batch", Line: line}
	// Only a read of exactly these briefs counts: an edit since, or a read still to come, leaves
	// nothing to vouch for them.
	if current && open == 0 && disputed == 0 {
		approve.Suggested = "reviewers found nothing open"
	}
	s.Choices = []gateChoice{approve,
		{Key: "r", Action: "reject", Label: "Reject with a note", Line: "You say what should change; the session revises the briefs and they come back to you."}}
	s.Footer = append([]gateChoice{{Key: "v", Label: "read the briefs"}, {Key: "s", Action: "stop", Label: "stop"}}, reverseKey(r)...)
	return s
}

// batchHistory says how many times the reviewers read the briefs, what each read found, and
// whether the briefs shown are the ones last read.
func batchHistory(reads []batchRead, revision int) []gateLine {
	if len(reads) == 0 {
		return []gateLine{{Warn: true, Text: "No reviewer has read these briefs."}}
	}
	times := "once"
	if len(reads) == 2 {
		times = "twice"
	} else if len(reads) > 2 {
		times = fmt.Sprintf("%d times", len(reads))
	}
	var parts []string
	for i, rd := range reads {
		found := "nothing blocking"
		if rd.p1 > 0 {
			found = fmt.Sprintf("%d blocking problem(s)", rd.p1)
		}
		parts = append(parts, fmt.Sprintf("the %s read found %s", ordinal(i+1), found))
	}
	lines := []gateLine{{Text: fmt.Sprintf("The reviewers read the briefs %s: %s.", times, strings.Join(parts, "; "))}}
	last := reads[len(reads)-1]
	switch {
	case last.revision != revision:
		lines = append(lines, gateLine{Warn: true, Text: "The briefs were edited after the last read; no reviewer has read this version."})
	case last.p1 > 0:
		lines = append(lines, gateLine{Warn: true, Text: fmt.Sprintf("Still open after the last read: %d (v shows them).", last.p1)})
	case len(reads) > 1:
		lines = append(lines, gateLine{Text: "Every blocking problem found was fixed."})
	}
	return lines
}

func ordinal(n int) string {
	if w := []string{"", "first", "second", "third", "fourth", "fifth"}; n < len(w) {
		return w[n]
	}
	return fmt.Sprintf("%dth", n)
}

func loopFileExists(id, name string) bool {
	_, err := os.Stat(loopFile(id, name))
	return err == nil
}
