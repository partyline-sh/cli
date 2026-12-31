package main

import (
	"fmt"
	"maps"
	"strings"

	tea "charm.land/bubbletea/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// The work a session has handed off, as one line under its row that opens into a line each:
//
//	▸ 2 subagents working
//	▾ 2 subagents · 1 builder working
//	    subagent   Audit the token flow            working
//
// → on the session's row opens it and ← closes it (on any other row the arrows move, as they
// always have); s does either, and so does a click on the line. The session's own row keeps its
// own state. A session with nothing handed off has no line, and a list that fills its window
// shows none: no session row is given up for one.

const menuSubsKey = "s"

// working is the row's handed-off work that is still running.
func (it tmuxMenuItem) working() []menuSub {
	var out []menuSub
	for _, s := range it.subs {
		if s.state == "working" {
			out = append(out, s)
		}
	}
	return out
}

// subSummary is "2 subagents · 1 builder working".
func subSummary(subs []menuSub) string {
	var kinds []string
	count := map[string]int{}
	for _, s := range subs {
		if count[s.kind] == 0 {
			kinds = append(kinds, s.kind)
		}
		count[s.kind]++
	}
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf("%d %s", count[k], k)
		if count[k] > 1 {
			parts[i] += "s"
		}
	}
	return strings.Join(parts, " · ") + " working"
}

// subLines is the lines under each row of the tab (by its index in m.items) that fit in room rows,
// how many they are, and whether any were left out. A closed group is one line; an open one that
// does not fit whole ends in a line counting the rest.
func (m menuModel) subLines(st gateStyle, w, room int) (lines map[int][]string, count int, cut bool) {
	lines = map[int][]string{}
	indent := strings.Repeat(" ", 2+menuTableFor(m.items, w).num+3)
	for i, it := range m.items {
		subs := it.working()
		if it.paneID == "" || len(subs) == 0 {
			continue
		}
		if count >= room {
			cut = true
			continue
		}
		open := m.subOpen[it.paneID]
		mark, hint := "▸ ", "→ open"
		if open {
			mark, hint = "▾ ", "← close"
		}
		if m.motion.prefs.ASCII {
			mark = map[bool]string{false: "+ ", true: "- "}[open]
		}
		head := indent + st.muted(mark+subSummary(subs))
		if i == m.sel {
			head += "  " + st.faint(hint+" · "+menuSubsKey)
		}
		group := []string{ansix.Truncate(head, w, "…")}
		if open {
			kindW := 0
			for _, s := range subs {
				kindW = max(kindW, runewidth.StringWidth(s.kind))
			}
			for j, s := range subs {
				left := room - count - len(group)
				if left <= 0 || left == 1 && j < len(subs)-1 {
					if left == 1 {
						group = append(group, indent+"    "+st.faint(fmt.Sprintf("… %d more", len(subs)-j)))
					}
					cut = true
					break
				}
				line := indent + "    " + st.muted(runewidth.FillRight(s.kind, kindW))
				if s.desc != "" {
					line += "  " + st.text(s.desc)
				}
				group = append(group, ansix.Truncate(line+"  "+st.fg(st.th.Success).Render(s.state), w, "…"))
			}
		}
		lines[i] = group
		count += len(group)
	}
	return lines, count, cut
}

// toggleSubs opens or closes the handed-off work of row i; want is -1 to close, +1 to open, 0 to
// flip. ok=false when the row has none, or is already as asked.
func (m menuModel) toggleSubs(i, want int) (menuModel, bool) {
	if m.tab != 0 || i < 0 || i >= len(m.items) || m.items[i].paneID == "" || len(m.items[i].working()) == 0 {
		return m, false
	}
	id := m.items[i].paneID
	open := m.subOpen[id]
	if want > 0 && open || want < 0 && !open {
		return m, false
	}
	next := maps.Clone(m.subOpen) // the model is copied by value: its map is never changed in place
	if next == nil {
		next = map[string]bool{}
	}
	next[id] = !open
	m.subOpen = next
	return m, true
}

// subsKey takes → ← and s for the selected row's handed-off work.
func (m menuModel) subsKey(k tea.KeyPressMsg) (menuModel, bool) {
	switch {
	case k.String() == "right":
		return m.toggleSubs(m.sel, +1)
	case k.String() == "left":
		return m.toggleSubs(m.sel, -1)
	case k.Text == menuSubsKey:
		return m.toggleSubs(m.sel, 0)
	}
	return m, false
}
