package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// ⇧R on a boundary's screen: restart the running sessions that can still read THIS boundary's
// folders (their read block was set before the folders, or their copies, existed), after a
// confirmation that lists them and says which are working right now. Sessions that need a
// restart only for other boundaries are left alone.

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

// openRestart opens the confirmation for g's sessions, or says there is nothing to restart.
func (m menuModel) openRestart(g boundaryGroup) menuModel {
	here, _ := staleHere(m.items, g)
	if len(here) == 0 {
		m.bui.note = "nothing to restart: every running session is kept from " + g.title()
		return m
	}
	m.bui.screen, m.bui.restart = bsRestart, here
	return m
}

func (m menuModel) restartView() tea.View {
	st := gateStyle{m.motion.theme()}
	g, _ := m.groupByKey(m.bui.group)
	body := []string{"These sessions can still read " + st.text(g.title()) + "'s folders. Each is restarted on its", "conversation and the model it is on, and is then kept from them.", ""}
	if slices.ContainsFunc(m.bui.restart, func(it tmuxMenuItem) bool { return !slices.Contains(it.staleFor, g.key()) }) {
		body = []string{"These sessions can still read " + st.text(g.title()) + "'s folders, or only the conversation search", "index. Each is restarted on its conversation and the model it is on, and is then", "kept from them.", ""}
	}
	working := 0
	for _, it := range m.bui.restart {
		label, tint, why := "restart", st.th.Text, "same conversation"
		indexOnly := !slices.Contains(it.staleFor, g.key())
		if indexOnly {
			why = "same conversation · it reads no boundary: the search index is then kept from it"
		}
		if note, ok := restartNote(it, ""); !ok && indexOnly {
			label, tint, why = "leave", st.th.Warning, note+": left running, can read the search index until restarted"
		} else if !ok {
			label, tint, why = "leave", st.th.Warning, note+": left running, can read the folders until restarted"
		}
		line := "  " + st.fg(tint).Render(menuCell(label, 8)) + menuCell(it.num, 3) + " " + menuCell(strings.TrimSpace(it.label), 22) + " " + st.muted(why)
		if it.status == "active" {
			working++
			line += "  " + st.fg(st.th.Warning).Render(workingNow)
		}
		body = append(body, line)
	}
	if working > 0 {
		body = append(body, "", st.fg(st.th.Warning).Render(fmt.Sprintf("%d %s working now: a restart ends the turn in progress.", working, plural(working, "is", "are"))))
	}
	return m.boundFrame("Restart for  "+m.lockGlyph()+g.title()+" ?", body, 0, "⏎ restart them", "esc back")
}

func (m menuModel) restartKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		m.bui.screen, m.bui.restart = bsDetail, nil
	case "enter":
		m.bui.busy = true
		return m, m.restartStale(m.bui.restart)
	}
	return m, nil
}

// restartStale restarts each session on its conversation, on the model it is on, so it is given
// the read block. One that cannot be restarted is named.
func (m menuModel) restartStale(stale []tmuxMenuItem) tea.Cmd {
	acts := m.act.bound
	return func() tea.Msg {
		done, failed := 0, []string{}
		for _, it := range stale {
			model := it.launchModel
			if model == "" {
				model = it.model
			}
			if note, ok := restartNote(it, ""); !ok {
				failed = append(failed, "tab "+it.num+": "+note)
				continue
			}
			if err := acts.restart(it, model); err != nil {
				failed = append(failed, "tab "+it.num+": "+firstLineOf(err.Error()))
				continue
			}
			done++
		}
		note := fmt.Sprintf("%d restarted.", done)
		if len(failed) > 0 {
			note += " Not restarted: " + strings.Join(failed, "; ")
		}
		return boundDone{note: note, groups: acts.groups(), items: acts.reload()}
	}
}
