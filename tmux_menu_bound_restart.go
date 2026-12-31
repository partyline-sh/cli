package main

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"
)

// ⇧R on a boundary: restart to apply (boundaryRestartPlan). The sessions in it that started under
// other rules, and the running sessions elsewhere that can still read ITS folders (their read
// block was set before the folders, or their copies, existed), are listed with what is done to
// each, and which are working right now; nothing is done until ⏎. Sessions that need a restart
// only for other boundaries are left alone.

// staleHere is the sessions that need a restart to be kept from g, and how many need one for a
// boundary that could not be worked out.
func staleHere(items []tmuxMenuItem, g boundaryGroup) (here []tmuxMenuItem, unknown int) {
	for _, it := range items {
		switch {
		case it.paneID == "" || !it.stale:
		case slices.Contains(it.staleFor, g.key()), slices.Contains(it.staleFor, staleIndex):
			here = append(here, it)
		case slices.Contains(it.staleFor, staleUnknown):
			unknown++
		}
	}
	return here, unknown
}

// workingNow is how a list marks a session that is working on a turn right now.
const workingNow = "working now"

// openRestart opens the confirmation for g, or says there is nothing to restart. back is where
// esc returns.
func (m menuModel) openRestart(g boundaryGroup, back boundScreen) menuModel {
	p := boundaryRestartPlan(g, m.items)
	if len(p.steps) == 0 {
		m.bui.note = "nothing to restart: every session in " + g.title() + " runs under its rules, and every running session is kept from it"
		return m
	}
	m.bui.group, m.bui.screen, m.bui.back, m.bui.plan = g.key(), bsRestart, back, p
	m.keys.arm()
	return m
}

func (m menuModel) restartView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, _ := m.groupByKey(m.bui.group)
	body := []string{"Each is restarted on its conversation and the model it is on: those in " + st.text(g.title()) + " under its",
		"rules as they are now, those elsewhere so they can no longer read its folders.", ""}
	body = append(body, planLines(st, m.bui.plan, "in the boundary", "elsewhere, so they can no longer read its folders")...)
	working := 0
	for _, s := range m.bui.plan.steps {
		if s.it.status == "active" && s.kind != stepKeep && s.kind != stepStale {
			working++
		}
	}
	if working > 0 {
		body = append(body, "", st.fg(st.th.Warning).Render(fmt.Sprintf("%d %s working now: a restart ends the turn in progress.", working, plural(working, "is", "are"))))
	}
	return m.boundFrame("Restart for  "+m.lockGlyph()+g.title()+" ?", body, 0, menuConfirmKey+" restart them")
}

func (m menuModel) restartKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		if m.bui.back == bsNone {
			return m.closeBound(""), nil
		}
		m.bui.screen, m.bui.plan = m.bui.back, boundPlan{}
	default:
		if !m.keys.confirms(k) {
			if k.Text == menuConfirmKey {
				m.bui.note = tooSoon
			}
			return m, nil
		}
		m.bui.busy = true
		acts, shown := m.act.bound, m.bui.plan
		g, _ := m.groupByKey(m.bui.group)
		return m, func() tea.Msg {
			res, now := acts.restartNow(g, shown)
			if res.Changed {
				return boundReplan{plan: now, groups: acts.groups(), items: acts.fresh()}
			}
			return boundDone{note: res.Note, groups: acts.groups(), items: acts.reload()}
		}
	}
	return m, nil
}
