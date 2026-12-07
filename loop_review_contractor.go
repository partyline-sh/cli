package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Reviewers are contractors: each reviewer of a run's round runs in a contractor window (role
// reviewer) under the run's session, so a review can be watched while it reads. The command, its
// read-only posture, environment and limits are runReviewer's, unchanged; only where it runs moves.

// reviewAt says where a review runs: for a run (owner) as its contractor, labelled with the round
// and slot; with no owner (a standalone `ptln loop review`), in this process.
type reviewAt struct {
	owner  *loopRun
	label  string // "r2-1": round 2, slot 1
	source string // the repository the snapshot under review was made from
}

// reviewResult is what the reviewer contractor hands back: the reviewer's final message and token
// use, or its failure with the engine's own diagnostics (for limits).
type reviewResult struct {
	Text   string     `json:"text"`
	Tokens loopTokens `json:"tokens"`
	Err    string     `json:"error,omitempty"`
	Diag   string     `json:"diag,omitempty"`
}

func (at reviewAt) run(ctx context.Context, e loopEngine, dir, prompt string) (string, loopTokens, error) {
	if at.owner == nil {
		return runReviewer(ctx, e, dir, prompt)
	}
	return runReviewerContractor(ctx, at, e, dir, prompt)
}

// reviewerGrace is how long a reviewer contractor may still take after the round's own timeout.
var reviewerGrace = time.Minute

// runReviewerContractor starts the reviewer as a contractor running `ptln loop _review` and waits
// for its result, for as long as the review may take. A variable so tests can see it.
var runReviewerContractor = func(ctx context.Context, at reviewAt, e loopEngine, dir, prompt string) (string, loopTokens, error) {
	r := at.owner
	promptFile := loopFile(r.ID, "review-"+at.label+"-"+safeFileName(e.String())+".prompt.md")
	if err := os.WriteFile(promptFile, []byte(prompt), 0o600); err != nil {
		return "", loopTokens{}, err
	}
	if err := boundaryAllowsLaunch(&Spec{Run: "loop", Label: "the loop's reviewer (" + e.String() + ")", Dir: dir, Source: r.Repo}); err != nil {
		return "", loopTokens{}, err
	}
	c := &contractor{ID: newContractorID(), Parent: builderParent(r), Loop: r.ID, Round: r.Round, Role: "reviewer", Engine: e.String(),
		Title: "review " + at.label, Dir: dir}
	c.Argv = []string{selfExe(), "loop", "_review", r.ID, promptFile, e.String(), dir, c.ID}
	if err := startContractor(c); err != nil {
		return "", loopTokens{}, fmt.Errorf("could not start the reviewer: %v", err)
	}
	// The contractor times its own review out (loopReviewTimeout) and ends its engine's process
	// group; this waits a minute longer, and only then closes the window, whose hangup the reviewer
	// also answers by ending the engine.
	var grace time.Time // set when the round gives up: a minute from then
	var ended *contractor
	for {
		if got, err := loadContractor(c.ID); err == nil && got.State != "running" && got.State != "starting" {
			ended = got
			break
		}
		if ctx.Err() != nil {
			if grace.IsZero() {
				grace = time.Now().Add(reviewerGrace)
			}
			if time.Now().After(grace) {
				stopContractor(c.ID)
				return "", loopTokens{}, fmt.Errorf("timed out")
			}
		}
		time.Sleep(time.Second)
	}
	var res reviewResult
	readLoopJSON(r.ID, "review-"+c.ID+".result.json", &res)
	// The contractor's result line was its reply's last line ("}" or a code fence); it says the
	// verdict instead, which is what `ptln loop status` and the Contractors tab show.
	if res.Err == "" && res.Text != "" {
		if p, err := parseLoopReview(res.Text); err == nil {
			verdict := p.Verdict
			if n := countP1(p.Findings); n > 0 {
				verdict += fmt.Sprintf(" · %d P1", n)
			}
			_ = updateContractor(c.ID, func(x *contractor) bool { x.Result = verdict; return true })
		}
	}
	switch {
	case res.Err != "":
		return res.Text, res.Tokens, &reviewerFailure{res.Err, res.Diag}
	case res.Text == "" && contractorClosedOutside(ended):
		// Closed before it could write a result: not a review that ran out of time.
		return "", res.Tokens, fmt.Errorf("%s", contractorWindowClosed)
	case res.Text == "":
		return "", res.Tokens, fmt.Errorf("the reviewer left no review")
	}
	return res.Text, res.Tokens, nil
}

// loopReviewMain is the hidden `ptln loop _review <id> <prompt-file> <engine> <dir> <contractor>`:
// a reviewer contractor's command. It runs the review as a round always has and writes the result
// for the round to read.
func loopReviewMain(args []string) {
	if len(args) != 5 {
		fatal(fmt.Errorf("usage: ptln loop _review <id> <prompt-file> <engine> <dir> <contractor>"))
	}
	if res := runReviewContractor(args); res.Err != "" {
		os.Exit(1) // the chip reads ✗; the round reads the result file either way
	}
}

// runReviewContractor runs the review and writes its result before returning. A hangup or SIGTERM (the
// window closed, the round gave up) cancels it, which ends the engine's process group.
func runReviewContractor(args []string) reviewResult {
	res := reviewResult{}
	r, err := loadLoopRun(args[0])
	if err != nil {
		res.Err = err.Error()
		return res
	}
	defer func() { writeLoopJSON(r.ID, "review-"+args[4]+".result.json", res) }()
	prompt, err := os.ReadFile(args[1])
	if err != nil {
		res.Err = err.Error()
		return res
	}
	es, err := parseLoopEngines(args[2])
	if err != nil {
		res.Err = err.Error()
		return res
	}
	fmt.Printf("partyline reviewer %s for loop %s, reading the work read-only\n", es[0], r.ID)
	closed, stop := signal.NotifyContext(withLaunchSource(context.Background(), r.Repo), syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithTimeout(closed, loopReviewTimeout)
	defer cancel()
	res.Text, res.Tokens, err = runReviewer(ctx, es[0], args[3], string(prompt))
	if err != nil {
		res.Err = err.Error()
		if closed.Err() != nil {
			// The engine reports any cancelled run as timed out; this one was hung up on.
			res.Err = contractorWindowClosed
		}
		var failed *reviewerFailure
		if errors.As(err, &failed) {
			res.Diag = failed.diag
		}
		fmt.Println("the review failed:", res.Err)
		return res
	}
	fmt.Println(termSafeLines(res.Text))
	return res
}

func countP1(fs []loopFinding) int {
	n := 0
	for _, f := range fs {
		if f.Priority == "P1" {
			n++
		}
	}
	return n
}
