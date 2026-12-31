package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The plans: what moving a session in, restarting to apply, and closing a session will do, each
// worked out before anything is done (a dry run), then done only once confirmed and only if a
// fresh reading still gives the same plan. The menu's screens, `ptln boundary move|restart|close`
// and the web page call these; boundary_plan.go works out a move's steps.

// boundaryStep is a step as a plan lists it.
type boundaryStep struct {
	Action  string          `json:"action"` // restart, close or leave
	Where   string          `json:"where"`  // folder (in the folder that joins, or in the boundary) or elsewhere
	Session boundarySession `json:"session"`
	Model   string          `json:"model,omitempty"` // the model it restarts on
	Why     string          `json:"why"`
	Working bool            `json:"working,omitempty"` // working on a turn now: a restart or close ends it
}

// boundaryPlanView is a plan as data.
type boundaryPlanView struct {
	ID       string           `json:"id"`   // planID: `--plan <id>` does it only while it is this plan
	Kind     string           `json:"kind"` // move, folder, restart or close
	Boundary string           `json:"boundary"`
	Session  *boundarySession `json:"session,omitempty"` // the session moved in or closed
	Folder   string           `json:"folder,omitempty"`  // the folder that joins
	Refused  string           `json:"refused,omitempty"` // why nothing can be done
	Advice   string           `json:"advice,omitempty"`  // what to do instead, for a refusal by the rules
	Steps    []boundaryStep   `json:"steps"`
}

// stepDone is what doing one step did.
type stepDone struct {
	Ref    string `json:"ref"`
	Pane   string `json:"pane"`
	Action string `json:"action"`
	Done   bool   `json:"done"`
	Error  string `json:"error,omitempty"`
}

// boundaryResult is what doing a plan did.
type boundaryResult struct {
	Note      string     `json:"note"`
	Restarted int        `json:"restarted"`
	Closed    int        `json:"closed"`
	Blocked   int        `json:"restarted_elsewhere"`
	Waiting   int        `json:"still_to_restart"`
	Failed    []string   `json:"failed,omitempty"`
	Steps     []stepDone `json:"steps,omitempty"`   // each restart and close, whether it was done
	Changed   bool       `json:"changed,omitempty"` // the plan changed before it was done: nothing was done
}

// ok: everything the plan does was done.
func (r boundaryResult) ok() bool { return !r.Changed && len(r.Failed) == 0 }

// stepAction is a step's kind as an action and where it is.
func stepAction(k boundStepKind) (action, where string) {
	switch k {
	case stepRestart:
		return "restart", "folder"
	case stepClose:
		return "close", "folder"
	case stepKeep:
		return "leave", "folder"
	case stepBlock:
		return "restart", "elsewhere"
	}
	return "leave", "elsewhere"
}

// view is p as data, for g, with the session it was made for (nil for none).
func (p boundPlan) view(g boundaryGroup, chosen *tmuxMenuItem) boundaryPlanView {
	v := boundaryPlanView{ID: planIDIn(p, g), Kind: p.kind, Boundary: g.title(), Folder: p.folder, Refused: p.refuse, Steps: []boundaryStep{}}
	if p.byRules {
		v.Advice = "A session is never switched to another engine or model for you. Edit the boundary to allow it (`ptln boundary edit --boundary " + quoteArg(g.title()) + "`), or start a new session in it (`ptln new`)."
	}
	if chosen != nil && chosen.paneID != "" {
		s := sessionOf(*chosen, nil)
		v.Session = &s
	}
	for _, s := range p.steps {
		action, where := stepAction(s.kind)
		var in *boundaryGroup
		if s.it.bound.in && s.it.bound.group == g.key() {
			in = &g
		}
		v.Steps = append(v.Steps, boundaryStep{Action: action, Where: where, Session: sessionOf(s.it, in), Model: s.model, Why: s.why,
			Working: s.it.status == "active" && (s.kind == stepRestart || s.kind == stepClose || s.kind == stepBlock)})
	}
	return v
}

// planMove is the plan for the session ref names joining the boundary name names.
func (a *boundaryActs) planMove(ref, name string) (boundPlan, tmuxMenuItem, boundaryGroup, error) {
	rows := a.fresh()
	chosen, err := boundarySessionRef(rows, ref)
	if err != nil {
		return boundPlan{}, chosen, boundaryGroup{}, err
	}
	groups := a.groups()
	gi, err := findGroup(groups, name)
	if err != nil {
		return boundPlan{}, chosen, boundaryGroup{}, err
	}
	g := groups[gi]
	if chosen.bound.in && chosen.bound.path != "" {
		return boundPlan{kind: "move", refuse: "it is already in " + chosen.bound.label + ". A session is not moved between boundaries: take its folder out of " + chosen.bound.label + " first"}, chosen, g, nil
	}
	return a.planFor(chosen, g, rows), chosen, g, nil
}

// planFolder is the plan for a folder joining g on its own, as the boundary form adds one.
func (a *boundaryActs) planFolder(dir string, g boundaryGroup, rows []tmuxMenuItem) boundPlan {
	return a.planFor(tmuxMenuItem{dir: dir}, g, rows)
}

// confirmed does shown once a fresh reading still gives it: the sessions and the boundaries are
// read again, replan works the plan out on them, and if it is not the plan shown nothing is done
// and the new one comes back (Changed), to be shown and confirmed in turn.
func (a *boundaryActs) confirmed(shown boundPlan, groupKey string, replan func(g boundaryGroup, rows []tmuxMenuItem) boundPlan, later bool) (boundaryResult, boundPlan) {
	rows, groups := a.fresh(), a.groups()
	gi := slices.IndexFunc(groups, func(g boundaryGroup) bool { return g.key() == groupKey })
	now := boundPlan{refuse: "the boundary was removed or changed since this was shown"}
	if gi >= 0 {
		now = replan(groups[gi], rows)
	}
	if !samePlan(shown, now) {
		return boundaryResult{Changed: true, Note: planChangedNote}, now
	}
	if now.refuse != "" {
		return boundaryResult{Note: "nothing done: " + now.refuse}, now
	}
	return a.runPlan(groups[gi], now, later), now
}

// planChangedNote is what a plan that changed before it was done says.
const planChangedNote = "What this does changed since it was shown. Nothing was done; check it again"

// runPlan declares the plan's folder, if it has one, then restarts and closes as it says. A step
// that fails is named in the result; the declaration is never undone for it. Each restart and
// close first checks that the pane still runs the session the plan was made for (menuSameSession).
// later leaves the sessions elsewhere to be restarted later.
func (a *boundaryActs) runPlan(g boundaryGroup, p boundPlan, later bool) boundaryResult {
	if p.folder != "" {
		if _, err := a.declare(p.folder, g); err != nil {
			why := "nothing changed: " + firstLineOf(err.Error())
			return boundaryResult{Note: why, Failed: []string{why}}
		}
	}
	var r boundaryResult
	did := func(s boundStep, action string, err error) bool {
		d := stepDone{Ref: rowRef(s.it), Pane: s.it.paneID, Action: action, Done: err == nil}
		if err != nil {
			d.Error = firstLineOf(err.Error())
			r.Failed = append(r.Failed, "tab "+rowRef(s.it)+": "+d.Error)
		}
		r.Steps = append(r.Steps, d)
		return err == nil
	}
	for _, s := range p.steps {
		switch {
		case s.kind == stepRestart || s.kind == stepBlock && !later:
			switch {
			case !did(s, "restart", a.restart(s.it, s.model)):
			case s.kind == stepRestart:
				r.Restarted++
			default:
				r.Blocked++
			}
		case s.kind == stepClose:
			if did(s, "close", a.close(s.it)) {
				r.Closed++
			}
		case s.kind == stepBlock || s.kind == stepStale:
			r.Waiting++
		}
	}
	r.Note = fmt.Sprintf("%d restarted, %d closed", r.Restarted, r.Closed)
	if p.folder != "" {
		r.Note = fmt.Sprintf("%s is now in %s. %s", tildeHome(p.folder), g.title(), r.Note)
	}
	if r.Blocked > 0 {
		r.Note += fmt.Sprintf(", %d elsewhere restarted", r.Blocked)
	}
	if r.Waiting > 0 {
		r.Note += fmt.Sprintf(", %d elsewhere still need a restart (the boundary's screen, %s)", r.Waiting, shiftKey("R"))
	}
	if len(r.Failed) > 0 {
		r.Note += ". Not done: " + strings.Join(r.Failed, "; ")
	}
	r.Note += "."
	return r
}

// moveNow does the move of the session in pane into g as shown, after a fresh check.
func (a *boundaryActs) moveNow(pane string, g boundaryGroup, shown boundPlan, later bool) (boundaryResult, boundPlan) {
	return a.confirmed(shown, g.key(), func(g boundaryGroup, rows []tmuxMenuItem) boundPlan {
		ci := slices.IndexFunc(rows, func(it tmuxMenuItem) bool { return it.paneID == pane })
		if ci < 0 {
			return boundPlan{refuse: "the session is no longer open"}
		}
		return a.planFor(rows[ci], g, rows)
	}, later)
}

// folderNow adds dir to g as shown, after a fresh check.
func (a *boundaryActs) folderNow(dir string, g boundaryGroup, shown boundPlan) (boundaryResult, boundPlan) {
	return a.confirmed(shown, g.key(), func(g boundaryGroup, rows []tmuxMenuItem) boundPlan { return a.planFolder(dir, g, rows) }, false)
}

// planIDIn is the id a plan is shown with: planID, and the boundary it is for and that boundary's
// rules, so an id shown for one boundary never does another's plan, and an id shown before the
// rules changed is not done after. A dry run prints it, and `--plan <id>` (and the web page) does
// the plan only while a fresh reading still gives this id.
func planIDIn(p boundPlan, g boundaryGroup) string {
	raw, _ := json.Marshal([]string{planID(p), g.key(), g.rulesHash()})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:5])
}

// planID names a plan by everything it does and to whom: the same id is the same plan.
func planID(p boundPlan) string {
	type step struct {
		Kind                                       boundStepKind
		Pane, Key, Conversation, Title, Model, Why string
		Working                                    bool
	}
	var steps []step
	for _, s := range p.steps {
		steps = append(steps, step{s.kind, s.it.paneID, s.it.sessKey, s.it.nativeID, sessionOf(s.it, nil).Title, s.model, s.why, s.it.status == "active"})
	}
	raw, _ := json.Marshal([]any{p.kind, p.folder, p.refuse, steps})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:5])
}
