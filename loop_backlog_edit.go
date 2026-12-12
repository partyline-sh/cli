package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// Adding to the backlog and changing an item: `ptln loop backlog add` and `edit`.

// backlogWork reads and checks what an item carries besides its title: each brief with the check
// every loop's brief passes, the checks and the config as `ptln loop batch start` checks them. One
// invalid brief refuses the lot, and the error names its file.
func backlogWork(f backlogFlags) (briefs []string, config *loopConfig, err error) {
	if f.ideaSet && len(f.briefs) > 0 {
		return nil, nil, fmt.Errorf("an item is an idea or a brief: give --idea or --brief, not both")
	}
	if len(f.briefs) == 0 && f.ideaSet && (len(f.checks) > 0 || f.config != "") {
		return nil, nil, fmt.Errorf("--checks and --config go with --brief; an idea has none until its brief is written")
	}
	for _, path := range f.briefs {
		text, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		if err := checkBrief(string(text)); err != nil {
			return nil, nil, fmt.Errorf("%s: %v", path, err)
		}
		briefs = append(briefs, string(text))
	}
	if err := checkCheckCommands(f.checks); err != nil {
		return nil, nil, err
	}
	if f.config != "" {
		if config, err = readLoopConfig(f.config); err != nil {
			return nil, nil, err
		}
	}
	return briefs, config, nil
}

func backlogAddCmd(f backlogFlags, out io.Writer) error {
	if f.title == "" || len(f.rest) > 0 {
		return fmt.Errorf("an item needs --title\n%s", backlogUsage)
	}
	briefs, config, err := backlogWork(f)
	if err != nil {
		return err
	}
	if len(briefs) == 0 && (len(f.checks) > 0 || f.config != "") {
		return fmt.Errorf("--checks and --config go with --brief")
	}
	dir := f.repo
	if dir == "" {
		dir, _ = os.Getwd()
	}
	repo, checkout, branch, err := backlogPlace(dir)
	if err != nil {
		return err
	}
	it := backlogItem{Repo: repo, Checkout: checkout, Branch: branch, Title: f.title, Kind: backlogIdea, Idea: f.idea, Briefs: briefs, Checks: f.checks, Config: config, AddedBy: "person"}
	if who := callingSession(); len(who.Keys) > 0 {
		it.AddedBy = "session"
		// Its loop will belong to this session only if the session works in the checkout the item
		// builds in. Added for another checkout (--repo), it has no session until one there starts it.
		if checkout != "" && who.Checkout == checkout {
			it.Session = &who
		}
	}
	switch {
	case len(briefs) > 1:
		it.Kind = backlogBatch
	case len(briefs) == 1:
		it.Kind = backlogBrief
	}
	it, err = backlogAdd(it)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "added %s to the backlog of %s (%s). It waits at the bottom of that repository's list.\n", it.ID, commonDirName(repo), it.label())
	if it.Kind != backlogIdea {
		fmt.Fprintf(out, "Its loop will build in %s on %s.\n", checkout, orNone(branch))
		if it.Session == nil {
			fmt.Fprintf(out, "No session is bound to it: %s.\n", backlogBindAdvice(it))
		}
		defer backlogAdviseListening(it, out) // the last line, after anything else there is to say
		if why := backlogCheckoutProblem(it); why != "" && !strings.Contains(why, "uncommitted") {
			fmt.Fprintf(out, "It cannot start as it is: %s.\n", why)
		}
	}
	return nil
}

func backlogEditCmd(f backlogFlags, out io.Writer) error {
	if len(f.rest) != 1 || len(f.briefs) > 1 || f.repo != "" {
		return fmt.Errorf("usage: ptln loop backlog edit <id> [--title <text>] [--idea <text> | --brief <file>] [--checks \"<cmd>\" ...] [--config <file>]")
	}
	if f.titleSet && f.title == "" {
		return fmt.Errorf("--title needs some text")
	}
	briefs, config, err := backlogWork(f)
	if err != nil {
		return err
	}
	if !f.titleSet && !f.ideaSet && len(briefs) == 0 && len(f.checks) == 0 && config == nil {
		return fmt.Errorf("nothing to change: give --title, --idea, --brief, --checks or --config")
	}
	who := callingSession()
	cwd, _ := os.Getwd()
	repo, checkout, branch, _ := backlogPlace(cwd)
	err = backlogEdit(f.rest[0], func(it *backlogItem) error {
		if it.Kind == backlogBatch && (f.ideaSet || len(briefs) > 0) {
			return fmt.Errorf("%s is a batch: its briefs are not replaced one at a time; remove it and add the batch again", it.ID)
		}
		if f.titleSet {
			it.Title = f.title
		}
		switch {
		case f.ideaSet:
			it.Kind, it.Idea, it.Briefs, it.Checks, it.Config = backlogIdea, f.idea, nil, nil, nil
		case len(briefs) == 1:
			it.Kind, it.Idea, it.Briefs = backlogBrief, "", briefs
			// The session that wrote the brief, in the checkout it wrote it in: where the item
			// builds and whose loop it is change together, or neither does.
			if len(who.Keys) > 0 && repo == it.Repo && checkout != "" && who.Checkout == checkout {
				it.Session, it.Checkout, it.Branch = &who, checkout, branch
			}
		}
		if f.ideaSet || len(briefs) > 0 || len(f.checks) > 0 || config != nil {
			it.Status, it.Reason, it.Cause = "", "", "" // changed work waits again; an old failure no longer describes it
		}
		if len(f.checks) > 0 || config != nil {
			if it.Kind == backlogIdea {
				return fmt.Errorf("%s is an idea: --checks and --config go with its brief (--brief <file>)", it.ID)
			}
			if len(f.checks) > 0 {
				it.Checks = f.checks
			}
			if config != nil {
				it.Config = config
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "changed %s\n", f.rest[0])
	if b, err := loadBacklog(); err == nil && len(briefs) == 1 {
		if it := b.find(f.rest[0]); it != nil && it.Session != nil && slices.Equal(it.Session.Keys, who.Keys) {
			backlogAdviseListening(*it, out)
		}
	}
	return nil
}

// backlogAdviseListening tells a Claude session an item was just bound to how it will hear of the
// item's start. A codex session is woken when idle, and is told nothing here.
func backlogAdviseListening(it backlogItem, out io.Writer) {
	if it.Kind != backlogIdea && it.Session != nil && it.Session.Engine == "claude" {
		fmt.Fprintln(out, backlogListenAdvice)
	}
}
