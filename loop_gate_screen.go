package main

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// The words of every screen that waits for the person (approve a loop, approve a batch, decide a
// disputed finding) and of a stopped run, as plain data: the approval popup draws it
// (loop_gate_render.go) and the web page shows it (loop_web_decide.go), so the two never word a
// decision differently. Every string that can hold text from a session, a reviewer or a builder
// has been through termSafe here; the popup puts each through it again as it draws.

// gateScreen is one item's screen, top to bottom.
type gateScreen struct {
	Run      string        `json:"run"`
	Kind     string        `json:"kind"`   // approve-loop, approve-batch, dispute, stopped
	Status   string        `json:"status"` // "needs you" or "stopped"
	Where    string        `json:"where"`  // repo · loop id · round R of 6, or repo · batch id · K steps
	Heading  string        `json:"heading"`
	Sections []gateSection `json:"sections"`
	Choices  []gateChoice  `json:"choices"`
	// Footer is the keys under the screen that do something to this item (v, s, x, or a note such
	// as d on the Loops tab); the popup adds its own ↑↓ and esc.
	Footer   []gateChoice `json:"footer"`
	Finding  string       `json:"finding,omitempty"` // the disputed finding a d or f decides
	Revision int          `json:"revision"`          // the brief revision an approval approves
}

// gateSection is a titled group of lines: WHAT HAPPENED, WHY IT NEEDS YOU, WHAT RUNS.
type gateSection struct {
	Title string     `json:"title"`
	Lines []gateLine `json:"lines"`
}

// gateLine is a sentence, or a labelled value (Label set), or a command (Code).
type gateLine struct {
	Label string `json:"label,omitempty"`
	Text  string `json:"text"`
	Code  bool   `json:"code,omitempty"`
	Warn  bool   `json:"warn,omitempty"` // something approving accepts: drawn in the warning colour
}

// gateChoice is one key and what pressing it causes. Action names the decision function it calls
// (approve, reject, dismiss, fix, stop, reverse); "" for a key that only shows something.
type gateChoice struct {
	Key       string `json:"key"`
	Action    string `json:"action,omitempty"`
	Label     string `json:"label"`
	Line      string `json:"line,omitempty"`
	Suggested string `json:"suggested,omitempty"` // who suggests it; never pre-selected
	Target    string `json:"target,omitempty"`    // reverse: the dismissal S<step>-<id> it reverses
	// then is the run state the decision handler leaves the run in, worked out from the same
	// conditions the handler reads; tests hold each line to it.
	then string
}

const (
	gateWhatHappened = "What happened"
	gateWhyYou       = "Why it needs you"
	gateWhatRuns     = "What runs"
	gateWhatToDo     = "What to do"
)

// gateScreenFor builds r's screen from what reload read once (in). Nil for a run that is neither
// waiting nor stopped: the popup keeps its running screen for those.
func gateScreenFor(r *loopRun, in gateInfo) *gateScreen {
	switch {
	case r.Remote != nil:
		return nil
	case r.State == loopAwaitYou:
		return disputeScreen(r, in)
	case r.State == loopAwaiting && batchPending(r):
		return approveBatchScreen(r, in)
	case r.State == loopAwaiting:
		return approveLoopScreen(r, in)
	case r.State == loopFailed || r.State == loopStopped:
		return stoppedScreen(r, in)
	}
	return nil
}

// loopWhere is the status line's right side for a run: repository, loop and round.
func loopWhere(r *loopRun) string {
	return fmt.Sprintf("%s · loop %s · round %d of %d", termSafe(repoLabel(r.Repo)), termSafe(r.ID), r.Round, loopMaxRounds)
}

func approveLoopScreen(r *loopRun, in gateInfo) *gateScreen {
	s := &gateScreen{Run: r.ID, Kind: "approve-loop", Status: "needs you", Where: loopWhere(r), Revision: r.Revision,
		Heading: "Approve this loop: " + sentence(termSafe(briefTitle(latestBrief(r))))}
	s.Sections = []gateSection{
		{Title: gateWhatHappened, Lines: []gateLine{{Text: "The session asks to build this: " + sentence(termSafe(in.goal))}}},
		{Title: gateWhyYou, Lines: []gateLine{{Text: "Nothing runs until you approve. If you do nothing, the loop waits here."}}},
		{Title: gateWhatRuns, Lines: whatRuns(r, in, false)},
	}
	approve := "Runs the checks now as a baseline; then the session builds, and partyline checks and reviews each round."
	if _, err := os.Stat(loopFile(r.ID, "baseline.json")); err == nil {
		// loopApproveRunLocked keeps the base and baseline of a run approved mid-way.
		approve = fmt.Sprintf("The session carries on building to brief %d; the run keeps its base and baseline.", r.Revision)
	}
	s.Choices = []gateChoice{
		{Key: "a", Action: "approve", Label: "Approve", Line: approve},
		{Key: "r", Action: "reject", Label: "Reject with a note", Line: "You say what should change; the session revises the brief and it comes back to you."},
	}
	s.Footer = []gateChoice{{Key: "v", Label: "read the brief"}, {Key: "s", Action: "stop", Label: "stop"}}
	return s
}

// whatRuns is the facts the person approves: where, the brief's revision, the steps of a batch,
// every check command and the reviewers.
func whatRuns(r *loopRun, in gateInfo, batch bool) []gateLine {
	lines := []gateLine{{Label: "where", Text: termSafe(repoLabel(r.Repo)) + " · " + termSafe(in.tab)}}
	if batch {
		for i, g := range strings.Split(strings.TrimSpace(in.goal), "\n") {
			label := ""
			if i == 0 {
				label = "steps"
			}
			lines = append(lines, gateLine{Label: label, Text: termSafe(g)})
		}
	}
	lines = append(lines, gateLine{Label: "brief", Text: termSafe(in.revision)})
	for i, c := range r.Checks {
		label := ""
		if i == 0 {
			label = "checks"
		}
		lines = append(lines, gateLine{Label: label, Text: "$ " + termSafe(c), Code: true})
	}
	if len(r.Checks) == 0 {
		lines = append(lines, gateLine{Label: "checks", Text: "none"})
	}
	// A legacy reviewer spec is one line; a config's description is a line per reviewer.
	reviewers := termSafe(r.Review)
	if r.Config != nil {
		reviewers = configDescription(r.Config)
	}
	for i, l := range strings.Split(strings.TrimSpace(reviewers), "\n") {
		label := ""
		if i == 0 {
			label = "reviewers"
		}
		lines = append(lines, gateLine{Label: label, Text: termSafe(l)})
	}
	return lines
}

// standingLines lists the arbiter's dismissals the person can still reverse with x.
func standingLines(r *loopRun) []gateLine {
	standing := gateStanding(r)
	if len(standing) == 0 {
		return nil
	}
	lines := []gateLine{{Text: fmt.Sprintf("The arbiter dismissed %d disputed finding(s); x reverses the first:", len(standing))}}
	for _, a := range standing {
		id := fmt.Sprintf("S%d-%s", a.Step, a.Finding.ID)
		lines = append(lines, gateLine{Text: fmt.Sprintf("%s (confidence %.2f): %s", termSafe(id), a.Confidence, termSafe(a.Finding.Claim))},
			gateLine{Text: "  dispute: " + termSafe(a.Finding.Dispute)}, gateLine{Text: "  arbiter: " + termSafe(a.Reason)})
	}
	return lines
}

// reverseKey is the x key where an arbiter dismissal stands, aimed at the first one as the popup's
// x is.
func reverseKey(r *loopRun) []gateChoice {
	standing := gateStanding(r)
	if len(standing) == 0 {
		return nil
	}
	id := fmt.Sprintf("S%d-%s", standing[0].Step, standing[0].Finding.ID)
	return []gateChoice{{Key: "x", Action: "reverse", Label: "reverse the arbiter's dismissal", Target: id,
		Line: "It goes back to you with the batch's other disputes.", then: "reversed"}}
}

func stoppedScreen(r *loopRun, in gateInfo) *gateScreen {
	s := &gateScreen{Run: r.ID, Kind: "stopped", Status: "stopped", Where: loopWhere(r), Revision: r.Revision}
	title := sentence(termSafe(briefTitle(latestBrief(r))))
	s.Heading = "This loop stopped: " + title
	if r.Batch != "" {
		s.Heading = fmt.Sprintf("This batch stopped at step %d: %s", r.Step, title)
	}
	happened := []gateLine{{Text: stopReason(r)}}
	happened = append(happened, standingLines(r)...)
	s.Sections = []gateSection{
		{Title: gateWhatHappened, Lines: happened},
		{Title: gateWhyYou, Lines: []gateLine{{Text: "Nothing more runs on it. The checkout and the review evidence are kept for you to look at; a fresh approved step starts the work again."}}},
	}
	s.Footer = append([]gateChoice{{Key: "v", Label: "details"}}, reverseKey(r)...)
	s.Footer = append(s.Footer, gateChoice{Key: "d", Label: "on the Loops tab deletes it"})
	return s
}

// stopReason says in plain words why a run stopped, from the event that stopped it.
func stopReason(r *loopRun) string {
	if r.State == loopStopped {
		return "You stopped it."
	}
	reason, note := "", r.Note
	evs, _ := loopEvents(r.ID)
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type == "failed" {
			reason, _ = evs[i].Data["reason"].(string)
			if evs[i].Note != "" {
				note = evs[i].Note
			}
			break
		}
	}
	note = termSafe(note)
	switch reason {
	case "stalled":
		return "It stalled: " + sentence(note) + " Partyline restarted it once and it stalled again."
	case "round_limit":
		return fmt.Sprintf("It used all %d rounds without passing its checks and reviews (%s).", loopMaxRounds, note)
	case "review_scope":
		return "The review found work outside the approved scope: " + sentence(note)
	}
	if note == "" {
		return "It failed."
	}
	return "It failed: " + sentence(note)
}

// sentence ends s with a full stop unless it already ends a sentence.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "!") {
		return s
	}
	return s + "."
}

// clip shortens s to n runes, ending in … when it cut.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
}
