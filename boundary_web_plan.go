package main

import (
	"fmt"
	"net/http"
)

// The page's plans: move a session in, add a folder, restart to apply, restart one session, close
// one. Each is two requests, as `ptln boundary move|restart|close` is a dry run and then --plan
// <id>: .../plan answers with the plan and its id; the change itself sends that id back, and is
// done only while a fresh reading still gives the same plan. A plan that changed is answered with
// the new one (409, "changed") and nothing is done; the *Now functions check once more as they act.

// bwPlanAsk is what a plan or its change names.
type bwPlanAsk struct {
	B       string `json:"b"`       // the boundary's key (or name)
	Session string `json:"session"` // a session's pane id
	Folder  string `json:"folder"`
	Plan    string `json:"plan"`  // the id the plan showed; only on the change
	Later   bool   `json:"later"` // a move: restart the sessions elsewhere later
}

// bwPlanned answers a plan request.
func bwPlanned(w http.ResponseWriter, head string, v boundaryPlanView) {
	bwJSON(w, http.StatusOK, map[string]any{"head": head, "plan": v})
}

// bwDo does a change once its plan is the one shown, as confirmPlan does for the command line.
// now is the plan's view as a fresh reading gives it; do acts and returns what it did, with the
// plan as it stood when it acted.
func bwDo(w http.ResponseWriter, ask bwPlanAsk, now boundaryPlanView, do func() (boundaryResult, boundaryPlanView)) {
	switch {
	case ask.Plan == "":
		bwRefuse(w, http.StatusBadRequest, "nothing was done: send the id of the plan that was shown")
		return
	case ask.Plan != now.ID:
		bwJSON(w, http.StatusConflict, map[string]any{"changed": true, "error": planChangedNote, "plan": now})
		return
	case now.Refused != "":
		bwJSON(w, http.StatusConflict, map[string]any{"error": "not possible: " + now.Refused, "advice": now.Advice, "plan": now})
		return
	case len(now.Steps) == 0 && now.Folder == "":
		bwJSON(w, http.StatusOK, map[string]any{"done": true, "note": "Nothing to do."})
		return
	}
	res, after := do()
	if res.Changed {
		bwJSON(w, http.StatusConflict, map[string]any{"changed": true, "error": res.Note, "plan": after})
		return
	}
	bwJSON(w, http.StatusOK, map[string]any{"done": res.ok(), "note": res.Note, "result": res})
}

// bwMovePlan is the plan for the session in pane joining g. A boundary with no name is refused by
// planFor, which says how to give it one.
func bwMovePlan(acts *boundaryActs, pane string, g boundaryGroup) (boundPlan, tmuxMenuItem, boundaryGroup, error) {
	if g.Name != "" {
		return acts.planMove(pane, g.Name)
	}
	rows := acts.fresh()
	chosen, err := boundarySessionRef(rows, pane)
	if err != nil {
		return boundPlan{}, chosen, g, err
	}
	return acts.planFor(chosen, g, rows), chosen, g, nil
}

// bwMove is the move plan for ask, answered with its view, or false once a refusal is answered.
func bwMove(w http.ResponseWriter, r *http.Request, ask *bwPlanAsk) (acts *boundaryActs, plan boundPlan, chosen tmuxMenuItem, g boundaryGroup, ok bool) {
	if !bwRead(w, r, ask) || !bwPane(w, ask.Session) {
		return
	}
	acts = boundaryWebActs()
	g, err := bwGroup(acts, ask.B)
	if err == nil {
		plan, chosen, g, err = bwMovePlan(acts, ask.Session, g)
	}
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	return acts, plan, chosen, g, true
}

func boundaryWebMovePlan(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	if _, plan, chosen, g, ok := bwMove(w, r, &ask); ok {
		bwPlanned(w, fmt.Sprintf("Move %s into %s?", sessionOf(chosen, nil).Title, g.title()), plan.view(g, &chosen))
	}
}

func boundaryWebMove(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, plan, chosen, g, ok := bwMove(w, r, &ask)
	if !ok {
		return
	}
	bwDo(w, ask, plan.view(g, &chosen), func() (boundaryResult, boundaryPlanView) {
		res, now := acts.moveNow(chosen.paneID, g, plan, ask.Later)
		return res, now.view(g, &chosen)
	})
}

// bwFolder is the plan for a folder in the person's home joining the boundary on its own.
func bwFolder(w http.ResponseWriter, r *http.Request, ask *bwPlanAsk) (acts *boundaryActs, plan boundPlan, folder string, g boundaryGroup, ok bool) {
	if !bwRead(w, r, ask) {
		return
	}
	folder, err := webFolder(ask.Folder)
	if err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	acts = boundaryWebActs()
	if g, err = bwGroup(acts, ask.B); err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	return acts, acts.planFolder(folder, g, acts.fresh()), folder, g, true
}

func boundaryWebFolderPlan(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	if _, plan, folder, g, ok := bwFolder(w, r, &ask); ok {
		bwPlanned(w, "Add "+tildeHome(folder)+" to "+g.title()+"?", plan.view(g, nil))
	}
}

func boundaryWebFolderAdd(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, plan, folder, g, ok := bwFolder(w, r, &ask)
	if !ok {
		return
	}
	bwDo(w, ask, plan.view(g, nil), func() (boundaryResult, boundaryPlanView) {
		res, now := acts.folderNow(folder, g, plan)
		return res, now.view(g, nil)
	})
}

// bwRestart is restarting g to apply its rules.
func bwRestart(w http.ResponseWriter, r *http.Request, ask *bwPlanAsk) (acts *boundaryActs, plan boundPlan, g boundaryGroup, ok bool) {
	if !bwRead(w, r, ask) {
		return
	}
	acts = boundaryWebActs()
	g, err := bwGroup(acts, ask.B)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	return acts, boundaryRestartPlan(g, acts.fresh()), g, true
}

func boundaryWebRestartPlan(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	if _, plan, g, ok := bwRestart(w, r, &ask); ok {
		bwPlanned(w, "Restart to apply "+g.title()+"?", plan.view(g, nil))
	}
}

func boundaryWebRestart(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, plan, g, ok := bwRestart(w, r, &ask)
	if !ok {
		return
	}
	bwDo(w, ask, plan.view(g, nil), func() (boundaryResult, boundaryPlanView) {
		res, now := acts.restartNow(g, plan)
		return res, now.view(g, nil)
	})
}
