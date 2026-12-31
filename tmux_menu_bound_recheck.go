package main

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// What B's confirmation showed is checked again at the moment it is confirmed: the sessions, their
// models and the boundaries are read afresh and the plan worked out again. If it differs from the
// one on screen, the new one is shown and nothing is done until it is confirmed in turn.

// boundReplan is a plan that changed between showing and confirming.
type boundReplan struct {
	plan   boundPlan
	sess   tmuxMenuItem
	groups []boundaryGroup
	items  []tmuxMenuItem
}

func (boundReplan) boundMsg() {}

// planFor is the plan for chosen joining g, with these rows.
func (a *boundaryActs) planFor(chosen tmuxMenuItem, g boundaryGroup, rows []tmuxMenuItem) boundPlan {
	if g.Name == "" {
		return boundPlan{kind: "move", refuse: "this boundary has no name, and a folder joins a boundary by its name. Give it one first (e on its row)"}
	}
	folder, err := a.root(chosen.dir)
	if err != nil {
		return boundPlan{kind: "move", refuse: err.Error()}
	}
	groups := a.groups() // the rules `boundary add` applies, so the plan is never one add refuses
	if err := joinedFolderError(groups, folder); err != nil {
		return boundPlan{kind: "move", refuse: err.Error()}
	}
	if err := nestedFolderError(groups, folder, slices.IndexFunc(groups, func(h boundaryGroup) bool { return h.key() == g.key() })); err != nil {
		return boundPlan{kind: "move", refuse: err.Error()}
	}
	return boundaryPlanFor(chosen, g, folder, rows, a.member(folder, g))
}

// recheckPlan does the plan on screen once a fresh reading still gives it (boundaryActs.moveNow,
// or folderNow for a folder added in the boundary's form); a different plan comes back to be shown
// and confirmed in turn.
func (m menuModel) recheckPlan(later bool) tea.Cmd {
	acts, shown, chosen := m.act.bound, m.bui.plan, m.bui.sess
	g, _ := m.groupByKey(m.bui.group)
	return func() tea.Msg {
		var res boundaryResult
		var now boundPlan
		if chosen.paneID == "" {
			res, now = acts.folderNow(shown.folder, g, shown)
		} else {
			res, now = acts.moveNow(chosen.paneID, g, shown, later)
		}
		if !res.Changed {
			return boundDone{note: res.Note, groups: acts.groups(), items: acts.reload()}
		}
		rows := acts.fresh()
		for _, it := range rows {
			if chosen.paneID != "" && it.paneID == chosen.paneID {
				chosen = it
			}
		}
		return boundReplan{plan: now, sess: chosen, groups: acts.groups(), items: rows}
	}
}

// samePlan: the two plans do the same thing to the same sessions, said the same way. A session is
// the same when its pane still holds the same session (key, conversation, title) and it is
// working, or not, as it was: one that started a turn since is shown again with "working now".
func samePlan(a, b boundPlan) bool { return planID(a) == planID(b) }

// replanned shows the new plan in place of the one confirmed, and waits to be confirmed again.
func (m menuModel) replanned(msg boundReplan) menuModel {
	m.bui.busy, m.bui.plan, m.bui.sess, m.bui.groups = false, msg.plan, msg.sess, msg.groups
	m.items = msg.items
	m = m.regroup()
	m.bui.note = "What this does changed since it was shown. Check it again; " + menuConfirmKey + " does what is shown now"
	m.keys.arm()
	return m
}
