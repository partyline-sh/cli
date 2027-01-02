package main

import (
	"fmt"
	"net/http"
)

// One session in a boundary, from the page: restart it under the rules as they are now, or close
// it (boundary_web_plan.go says how a plan is shown and done).

// bwInGroup is the open session in pane, which must be in g.
func bwInGroup(w http.ResponseWriter, acts *boundaryActs, ask *bwPlanAsk) (it tmuxMenuItem, g boundaryGroup, ok bool) {
	if !bwPane(w, ask.Session) {
		return
	}
	g, err := bwGroup(acts, ask.B)
	if err == nil {
		it, err = boundarySessionRef(acts.fresh(), ask.Session)
	}
	if err == nil && (!it.bound.in || it.bound.group != g.key()) {
		err = fmt.Errorf("tab %s is not in %s", rowRef(it), g.title())
	}
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	return it, g, true
}

func bwRestartOne(w http.ResponseWriter, r *http.Request, ask *bwPlanAsk) (acts *boundaryActs, plan boundPlan, it tmuxMenuItem, g boundaryGroup, ok bool) {
	if !bwRead(w, r, ask) {
		return
	}
	acts = boundaryWebActs()
	if it, g, ok = bwInGroup(w, acts, ask); ok {
		plan = boundaryRestartOnePlan(it, g)
	}
	return
}

func boundaryWebRestartOnePlan(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	if _, plan, it, g, ok := bwRestartOne(w, r, &ask); ok {
		bwPlanned(w, fmt.Sprintf("Restart %s?", sessionOf(it, nil).Title), plan.view(g, &it))
	}
}

func boundaryWebRestartOne(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, plan, it, g, ok := bwRestartOne(w, r, &ask)
	if !ok {
		return
	}
	bwDo(w, ask, plan.view(g, &it), func() (boundaryResult, boundaryPlanView) {
		res, now := acts.restartOneNow(it.paneID, g, plan)
		return res, now.view(g, &it)
	})
}

// bwClose is closing a session in g, with why it is in g: its folder is, and taking that folder out
// would free these tabs as well (boundaryWhyIn).
func bwClose(w http.ResponseWriter, r *http.Request, ask *bwPlanAsk) (acts *boundaryActs, plan boundPlan, it tmuxMenuItem, g boundaryGroup, ok bool) {
	if !bwRead(w, r, ask) {
		return
	}
	acts = boundaryWebActs()
	if _, _, ok = bwInGroup(w, acts, ask); !ok {
		return
	}
	plan, it, g, err := acts.planClose(ask.Session)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return acts, plan, it, g, false
	}
	return acts, plan, it, g, true
}

func boundaryWebClosePlan(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, plan, it, g, ok := bwClose(w, r, &ask)
	if !ok {
		return
	}
	folder, why, frees := boundaryWhyIn(it, g, acts.fresh())
	bwJSON(w, http.StatusOK, map[string]any{"head": fmt.Sprintf("Take %s out of %s?", sessionOf(it, nil).Title, g.title()),
		"plan": plan.view(g, &it), "why": capitalize(why), "folder": folder, "frees": orEmpty(frees), "stops": procStopsText(it.paneID)})
}

func boundaryWebClose(w http.ResponseWriter, r *http.Request) {
	var ask bwPlanAsk
	acts, plan, it, g, ok := bwClose(w, r, &ask)
	if !ok {
		return
	}
	// Closing from this page stops what the session started, as the Sessions tab's x does.
	closing, closeRow := *acts, acts.close
	closing.close = func(row tmuxMenuItem) error {
		_, err := procCloseSession(row.paneID, func() error { return closeRow(row) })
		return err
	}
	bwDo(w, ask, plan.view(g, &it), func() (boundaryResult, boundaryPlanView) {
		res := closing.closeNow(it.paneID, plan)
		if !res.Changed {
			return res, boundaryPlanView{}
		}
		now, again, h, err := acts.planClose(it.paneID)
		if err != nil {
			return res, boundaryPlanView{Refused: firstLineOf(err.Error()), Steps: []boundaryStep{}}
		}
		return res, now.view(h, &again)
	})
}
