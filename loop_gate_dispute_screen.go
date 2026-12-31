package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The decide-a-disputed-finding screen, which also shows a finding still open after the review
// limit (askAtLimit) and a batch's deferred findings (startDeferredReview). Each choice's words
// come from the conditions loopDecideDisputeLocked and batchDeferredDecided read, so neither key
// promises what its handler does not do.

func disputeScreen(r *loopRun, in gateInfo) *gateScreen {
	t := in.dispute
	s := &gateScreen{Run: r.ID, Kind: "dispute", Status: "needs you", Where: loopWhere(r), Finding: termSafe(t.ID), Revision: r.Revision}
	deferred := r.Batch != "" && strings.HasPrefix(t.ID, "S")
	limit := atReviewLimit(t)
	engine := termSafe(t.Engine)
	if engine == "" {
		engine = "a reviewer"
	}
	engine = strings.ToUpper(engine[:1]) + engine[1:]
	happened := []gateLine{}
	builder := ""
	switch {
	case limit:
		s.Heading = fmt.Sprintf("A blocking finding is still open after %d reviews. You decide.", loopMaxReviews)
		happened = append(happened, gateLine{Text: fmt.Sprintf("Still open after %d reviews.", loopMaxReviews)},
			gateLine{Text: engine + " found: " + sentence(clip(termSafe(t.Claim), 240))})
		if reviewersAgreed(r, t.ID) {
			happened = append(happened, gateLine{Text: "Another reviewer was asked and agreed it blocks."})
		}
		builder = builderDisputed(r, t.ID)
	case deferred:
		s.Heading = "A finding deferred during the batch needs your ruling."
		happened = append(happened, gateLine{Text: engine + " found: " + sentence(clip(termSafe(t.Claim), 240))})
		builder = t.Dispute
	default:
		s.Heading = "A reviewer and the builder disagree. You decide."
		happened = append(happened, gateLine{Text: engine + " found: " + sentence(clip(termSafe(t.Claim), 240))})
		builder = t.Dispute
	}
	if builder != "" {
		happened = append(happened, gateLine{Text: "The builder says: " + sentence(clip(termSafe(builder), 240))})
	}
	if row := reviewCounts(r); limit && row != "" {
		happened = append(happened, gateLine{Text: "Blocking findings each review left, oldest first: " + row + "."})
	}
	arbiter, arbiterLine := arbiterSuggestion(r, t.ID)
	if arbiterLine != "" {
		happened = append(happened, gateLine{Text: arbiterLine})
	}
	happened = append(happened, standingLines(r)...)
	why := "It is marked blocking, so the loop can't pass while it is open. If you do nothing, the loop waits here."
	if deferred {
		why = "The batch's deferred findings are put to you one at a time, and nothing more is built for them until you rule. If you do nothing, they wait here."
	}
	s.Sections = []gateSection{{Title: gateWhatHappened, Lines: happened}, {Title: gateWhyYou, Lines: []gateLine{{Text: why}}}}
	d, f := disputeChoices(r, t, deferred)
	switch {
	case arbiter == "dismiss":
		d.Suggested = "the arbiter suggests this"
	case arbiter == "fix":
		f.Suggested = "the arbiter suggests this"
	case builder != "":
		d.Suggested = "the builder suggests this"
	}
	s.Choices = []gateChoice{d, f}
	s.Footer = append([]gateChoice{{Key: "v", Label: "the finding and code"}, {Key: "s", Action: "stop", Label: "stop"}}, reverseKey(r)...)
	return s
}

// disputeChoices words d (dismiss) and f (fix) from what the decision handler will do.
func disputeChoices(r *loopRun, t loopTracked, deferred bool) (d, f gateChoice) {
	d = gateChoice{Key: "d", Action: "dismiss"}
	f = gateChoice{Key: "f", Action: "fix"}
	fix := clip(termSafe(t.Fix), 80)
	if deferred {
		return deferredChoices(r, t, d, f)
	}
	left := loopMaxRounds - r.Round
	if left <= 0 {
		// loopDecideDisputeLocked: at the round limit either ruling fails the run.
		d.Label, d.then = "Dismiss it; the loop still stops", loopFailed
		d.Line = fmt.Sprintf("All %d rounds are used, so the run fails either way: the ruling is recorded, and the checkout and evidence are kept.", loopMaxRounds)
		f.Label, f.then = "No round left to fix it", loopFailed
		f.Line = fmt.Sprintf("All %d rounds are used: the run fails and nothing is fixed; the ruling is recorded, and the checkout and evidence are kept.", loopMaxRounds)
		return d, f
	}
	d.Label, d.then = "Accept the risk and carry on", loopBuilding
	d.Line = fmt.Sprintf("It is not raised again; the builder finishes the work and reports (%s).", roundsLeft(left))
	f.Label, f.then = "Make the builder fix it", loopBuilding
	f.Line = fmt.Sprintf("One more round to fix it (%s).", roundsLeft(left))
	if fix != "" {
		f.Line = fmt.Sprintf("One more round to fix it: %s (%s).", strings.TrimSuffix(fix, "."), roundsLeft(left))
	}
	return d, f
}

func roundsLeft(n int) string {
	if n == 1 {
		return "1 round left"
	}
	return fmt.Sprintf("%d rounds left", n)
}

// deferredChoices follows batchDeferredDecided: the next deferred finding, the batch ended, or the
// fixes built.
func deferredChoices(r *loopRun, t loopTracked, d, f gateChoice) (gateChoice, gateChoice) {
	b, err := loadBatch(r.Batch)
	if err != nil {
		d.Label, f.Label = "Dismiss it", "Mark it to fix"
		return d, f
	}
	next, fixes := 0, 0
	for _, x := range b.Deferred {
		switch {
		case x.ID == t.ID:
		case x.Decision == "deferred":
			next++
		case x.Decision == "fix":
			fixes++
		}
	}
	switch {
	case next > 0:
		d.Label, d.then = "Dismiss it", loopAwaitYou
		d.Line = fmt.Sprintf("Recorded; the next deferred finding (%d left) is put to you.", next)
		f.Label, f.then = "Mark it to fix", loopAwaitYou
		f.Line = fmt.Sprintf("Recorded; the next deferred finding (%d left) is put to you. The fixes are built after your last ruling.", next)
	case b.Stopped || b.Failed:
		d.Label, d.then = "Dismiss it", loopPRReady
		f.Label, f.then = "Mark it to fix", loopPRReady
		d.Line, f.Line = "Recorded for follow-up; nothing runs now.", "Recorded for follow-up; nothing runs now."
	case fixes == 0:
		d.Label, d.then = "Accept the risk; the batch is done", loopPRReady
		d.Line = "Every deferred finding is then dismissed; nothing more is built."
		f.Label, f.then = "Make the builder fix it", loopBuilding
		f.Line = "The builder fixes it on the batch's branch; the fix is checked and reviewed."
	default:
		d.Label, d.then = "Accept the risk and carry on", loopBuilding
		d.Line = fmt.Sprintf("The builder then fixes the %d finding(s) you ruled fix; they are checked and reviewed.", fixes)
		f.Label, f.then = "Make the builder fix it", loopBuilding
		f.Line = fmt.Sprintf("The builder fixes it with the %d other(s) you ruled fix; they are checked and reviewed.", fixes)
	}
	return d, f
}

// atReviewLimit: the finding was put to the person by askAtLimit, not disputed by the builder.
func atReviewLimit(t loopTracked) bool {
	return strings.HasPrefix(t.Dispute, fmt.Sprintf("Still open after %d reviews", loopMaxReviews))
}

// reviewersAgreed: a reviewer asked about the finding (confirmBlockers) answered agree.
func reviewersAgreed(r *loopRun, id string) bool {
	files, _ := filepath.Glob(loopFile(r.ID, "review-a*.json"))
	for _, file := range files {
		if strings.HasSuffix(file, ".result.json") {
			continue
		}
		var rv loopReview
		readLoopJSON(r.ID, filepath.Base(file), &rv)
		for _, a := range rv.Answers {
			if strings.EqualFold(strings.TrimSpace(a.ID), id) && a.Status == "agree" {
				return true
			}
		}
	}
	return false
}

// builderDisputed is the reason the builder last gave for disputing id in a report, or "".
func builderDisputed(r *loopRun, id string) string {
	reason := ""
	for n := 1; n <= r.Round; n++ {
		report, _ := os.ReadFile(loopFile(r.ID, fmt.Sprintf("ready-%d.md", n)))
		for _, d := range builderDisputes(string(report)) {
			if strings.EqualFold(d.id, id) {
				reason = d.reason
			}
		}
	}
	return reason
}

// reviewCounts is the blocking findings each review left, oldest first; a round whose checks
// failed was not reviewed and shows as "checks".
func reviewCounts(r *loopRun) string {
	var parts []string
	for n := 1; n <= r.Round; n++ {
		if loopFileExists(r.ID, fmt.Sprintf("findings-%d.json", n)) {
			var ts []loopTracked
			readLoopJSON(r.ID, fmt.Sprintf("findings-%d.json", n), &ts)
			p1 := 0
			for _, t := range ts {
				if t.Priority == "P1" && t.Dropped == "" {
					p1++
				}
			}
			parts = append(parts, fmt.Sprint(p1))
		} else if loopFileExists(r.ID, fmt.Sprintf("check-failures-%d.json", n)) {
			parts = append(parts, "checks")
		}
	}
	return strings.Join(parts, " · ")
}

// arbiterSuggestion is the arbiter's ruling on a batch's deferred finding id, if one ran, and a
// line saying what it was.
func arbiterSuggestion(r *loopRun, id string) (string, string) {
	if r.Batch == "" {
		return "", ""
	}
	b, err := loadBatch(r.Batch)
	if err != nil {
		return "", ""
	}
	for i := len(b.Arbitrated) - 1; i >= 0; i-- {
		a := b.Arbitrated[i]
		if fmt.Sprintf("S%d-%s", a.Step, a.Finding.ID) != id {
			continue
		}
		switch {
		case a.Decision != "" && a.Reversed:
			return a.Decision, fmt.Sprintf("The arbiter ruled %s (confidence %.2f); you reversed that.", a.Decision, a.Confidence)
		case a.Decision != "":
			return a.Decision, fmt.Sprintf("The arbiter ruled %s (confidence %.2f).", a.Decision, a.Confidence)
		case a.Leaning != "":
			return a.Leaning, fmt.Sprintf("The arbiter leaned to %s but was not sure enough (confidence %.2f, under %.2f).", a.Leaning, a.Confidence, a.Bar)
		}
		return "", ""
	}
	return "", ""
}
