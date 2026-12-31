package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// `ptln boundary show|move|restart|close`: the boundaries' sessions, and the three changes that
// restart or close sessions. Each prints what it will do and does it only once confirmed (--yes,
// or y at the prompt in a terminal); --dry-run prints and stops. They act through the same
// functions as the ctrl-\ menu's Boundaries screen (boundary_manage*.go).

// manageFlags is what show, move, restart and close take.
type manageFlags struct {
	args             []string
	to, plan         string // --to, and --plan: the plan id a dry run printed, done only while it stands
	dry, yes, asJSON bool
}

func parseManageFlags(sub string, args []string) (manageFlags, error) {
	var f manageFlags
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch {
		case name == "--to" && sub == "move":
			if !joined {
				if i++; i >= len(args) {
					return f, fmt.Errorf("--to needs a value")
				}
				value = args[i]
			}
			f.to = value
		case name == "--plan" && sub != "show":
			if !joined {
				if i++; i >= len(args) {
					return f, fmt.Errorf("--plan needs the id a dry run printed")
				}
				value = args[i]
			}
			f.plan = value
		case args[i] == "--dry-run" && sub != "show":
			f.dry = true
		case (args[i] == "--yes" || args[i] == "-y") && sub != "show":
			f.yes = true
		case args[i] == "--json":
			f.asJSON = true
		case strings.HasPrefix(args[i], "-"):
			return f, fmt.Errorf("ptln boundary %s: unknown flag %s\n%s", sub, args[i], boundaryUsage)
		default:
			f.args = append(f.args, args[i])
		}
	}
	if len(f.args) != 1 || sub == "move" && f.to == "" {
		return f, fmt.Errorf("%s", boundaryUsage)
	}
	return f, nil
}

// boundaryManageCmd runs show, move, restart and close with the actions given.
func boundaryManageCmd(acts *boundaryActs, sub string, args []string, in io.Reader, out io.Writer) error {
	f, err := parseManageFlags(sub, args)
	if err != nil {
		return err
	}
	switch sub {
	case "show":
		return boundaryShow(acts, f, out)
	case "move":
		plan, chosen, g, err := acts.planMove(f.args[0], f.to)
		if err != nil {
			return err
		}
		head := fmt.Sprintf("Move %s (%s, %s) into %s", rowRef(chosen), chosen.paneID, sessionOf(chosen, nil).Title, g.title())
		return confirmPlan(f, plan.view(g, &chosen), head, in, out, func() (boundaryResult, boundPlan) {
			return acts.moveNow(chosen.paneID, g, plan, false)
		}, g)
	case "restart":
		plan, g, err := acts.planRestart(f.args[0])
		if err != nil {
			return err
		}
		return confirmPlan(f, plan.view(g, nil), "Restart to apply "+g.title(), in, out, func() (boundaryResult, boundPlan) {
			return acts.restartNow(g, plan)
		}, g)
	}
	plan, it, g, err := acts.planClose(f.args[0])
	if err != nil {
		return err
	}
	return confirmPlan(f, plan.view(g, &it), fmt.Sprintf("Close %s (%s, %s)", rowRef(it), it.paneID, sessionOf(it, nil).Title), in, out, func() (boundaryResult, boundPlan) {
		return acts.closeNow(it.paneID, plan), plan
	}, g)
}

// boundaryInteractive says whether in is a terminal a person can answer at. A variable so a test
// can answer.
var boundaryInteractive = func(in io.Reader) bool {
	f, ok := in.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// planOutput is a plan, and what doing it did, as --json prints them.
type planOutput struct {
	Plan   boundaryPlanView `json:"plan"`
	Done   bool             `json:"done"`
	Result *boundaryResult  `json:"result,omitempty"`
}

// confirmPlan prints the plan, asks, and does it. A refused plan, one not confirmed, and one that
// changed before it was done are errors, so a script sees that nothing was done.
func confirmPlan(f manageFlags, v boundaryPlanView, head string, in io.Reader, out io.Writer, do func() (boundaryResult, boundPlan), g boundaryGroup) error {
	emit := func(res *boundaryResult) {
		if f.asJSON {
			b, _ := json.MarshalIndent(planOutput{Plan: v, Done: res != nil && res.ok(), Result: res}, "", "  ")
			fmt.Fprintln(out, string(b))
		}
	}
	if !f.asJSON {
		printPlan(out, head, v)
	}
	switch {
	case f.plan != "" && f.plan != v.ID:
		emit(nil)
		return fmt.Errorf("nothing was done: the plan is no longer %s but %s, shown above. Look at it, then run again with --plan %s", f.plan, v.ID, v.ID)
	case v.Refused != "":
		emit(nil)
		return fmt.Errorf("not possible: %s", v.Refused) // said once, here: printPlan leaves it out
	case len(v.Steps) == 0 && v.Folder == "":
		emit(nil)
		if !f.asJSON {
			fmt.Fprintln(out, "Nothing to do.")
		}
		return nil
	case f.dry:
		emit(nil)
		if !f.asJSON {
			fmt.Fprintln(out, "Dry run: nothing was done.")
		}
		return nil
	case !f.yes && (f.asJSON || !boundaryInteractive(in)):
		emit(nil)
		return fmt.Errorf("nothing was done: confirm with --yes")
	case !f.yes:
		fmt.Fprint(out, "Do it? [y/N] ")
		var answer string
		_, _ = fmt.Fscanln(in, &answer)
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return fmt.Errorf("nothing was done")
		}
	}
	res, now := do()
	if res.Changed {
		v = now.view(g, v.sessionItem())
		emit(&res)
		if !f.asJSON {
			printPlan(out, "What it would do now", v)
		}
		return fmt.Errorf("%s", res.Note)
	}
	emit(&res)
	if !f.asJSON {
		fmt.Fprintln(out, res.Note)
	}
	if len(res.Failed) > 0 {
		return fmt.Errorf("not every step was done")
	}
	return nil
}

// sessionItem is the plan's session as a row, for showing a new plan for it.
func (v boundaryPlanView) sessionItem() *tmuxMenuItem {
	if v.Session == nil {
		return nil
	}
	s := v.Session
	return &tmuxMenuItem{num: s.Tab, ref: s.Ref, paneID: s.Pane, sessKey: s.Key, nativeID: s.Conversation, label: s.Title, engine: s.Engine, model: s.Model, status: s.State, dir: s.Folder}
}
