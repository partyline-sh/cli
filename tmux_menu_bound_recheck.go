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
func (a *menuBoundActs) planFor(chosen tmuxMenuItem, g boundaryGroup, rows []tmuxMenuItem) boundPlan {
	if g.Name == "" {
		return boundPlan{refuse: "this boundary has no name, and a folder joins a boundary by its name. Give it one first (e on its row)"}
	}
	folder, err := a.root(chosen.dir)
	if err != nil {
		return boundPlan{refuse: err.Error()}
	}
	groups := a.groups() // the rule `boundary add` applies, so the plan is never one add refuses
	if err := nestedFolderError(groups, folder, slices.IndexFunc(groups, func(h boundaryGroup) bool { return h.key() == g.key() })); err != nil {
		return boundPlan{refuse: err.Error()}
	}
	return boundaryPlanFor(chosen, g, folder, rows, a.member(folder, g))
}

// recheckPlan works the plan out again from fresh state, then does it if nothing changed.
func (m menuModel) recheckPlan(later bool) tea.Cmd {
	acts, shown, chosen, key := m.act.bound, m.bui.plan, m.bui.sess, m.bui.group
	return func() tea.Msg {
		rows, groups := acts.fresh(), acts.groups()
		gi := slices.IndexFunc(groups, func(g boundaryGroup) bool { return g.key() == key })
		ci := slices.IndexFunc(rows, func(it tmuxMenuItem) bool { return it.paneID == chosen.paneID })
		var now boundPlan
		switch {
		case gi < 0:
			now = boundPlan{refuse: "the boundary was removed or changed since this was shown"}
		case ci < 0:
			now = boundPlan{refuse: "the session is no longer open"}
		default:
			chosen = rows[ci]
			now = acts.planFor(chosen, groups[gi], rows)
		}
		if !samePlan(shown, now) {
			return boundReplan{plan: now, sess: chosen, groups: groups, items: rows}
		}
		return runPlan(acts, groups[gi], now, later)
	}
}

// samePlan: the two plans do the same thing to the same sessions, said the same way.
func samePlan(a, b boundPlan) bool {
	return a.refuse == b.refuse && a.folder == b.folder && slices.EqualFunc(a.steps, b.steps, func(x, y boundStep) bool {
		return x.kind == y.kind && x.it.paneID == y.it.paneID && x.model == y.model && x.why == y.why
	})
}

// replanned shows the new plan in place of the one confirmed, and waits to be confirmed again.
func (m menuModel) replanned(msg boundReplan) menuModel {
	m.bui.busy, m.bui.plan, m.bui.sess, m.bui.groups = false, msg.plan, msg.sess, msg.groups
	m.items = msg.items
	m = m.regroup()
	m.bui.note = "What this does changed since it was shown. Check it again; ⏎ does what is shown now"
	return m
}
