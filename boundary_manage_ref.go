package main

import (
	"fmt"
	"strconv"
	"strings"
)

// How the command line and the web page name an open session. A pane id (%12), partyline's key
// and the engine's conversation id each name one session and stay with it; a tab number (11, or
// 11.2 for the second session of a split window) and a title are for typing, and can name another
// session once windows are renumbered or renamed. Scripts use the pane id (or --plan).

// sessionsWithRefs is the open sessions, each with its ref (rowRef): num, or num.n in a window
// that holds more than one.
func sessionsWithRefs(rows []tmuxMenuItem) []tmuxMenuItem {
	var out []tmuxMenuItem
	per := map[string]int{}
	for _, it := range rows {
		if it.paneID != "" && it.engine != "" {
			out = append(out, it)
			per[it.num]++
		}
	}
	nth := map[string]int{}
	for i := range out {
		if out[i].ref == "" {
			nth[out[i].num]++
			out[i].ref = out[i].num
			if per[out[i].num] > 1 {
				out[i].ref += "." + strconv.Itoa(nth[out[i].num])
			}
		}
	}
	return out
}

// boundarySessionRef finds the open session ref names. An id (pane, key, conversation) is taken
// as it is; a tab or a title must name exactly one session, and a number that is one session's tab
// and another's title names two.
func boundarySessionRef(rows []tmuxMenuItem, ref string) (tmuxMenuItem, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return tmuxMenuItem{}, fmt.Errorf("which session? give its pane id (%%12), tab, key or title")
	}
	sessions := sessionsWithRefs(rows)
	var ids, found []tmuxMenuItem
	for _, it := range sessions {
		if it.paneID == ref || it.sessKey == ref || it.nativeID == ref {
			ids = append(ids, it)
		}
		if tab := strings.TrimPrefix(ref, "#"); it.num == tab || it.ref == tab || strings.EqualFold(sessionOf(it, nil).Title, ref) {
			found = append(found, it)
		}
	}
	if len(ids) == 1 {
		return ids[0], nil
	}
	switch found = append(ids, found...); {
	case len(found) == 0:
		return tmuxMenuItem{}, fmt.Errorf("no open session is %q. `ptln boundary ls --json` lists them with their pane ids", ref)
	case len(found) == 1:
		return found[0], nil
	}
	var names []string
	seen := map[string]bool{}
	for _, it := range found {
		if !seen[it.paneID] {
			seen[it.paneID] = true
			names = append(names, fmt.Sprintf("%s %s (%s)", it.ref, it.paneID, sessionOf(it, nil).Title))
		}
	}
	if len(names) == 1 {
		return found[0], nil
	}
	return tmuxMenuItem{}, fmt.Errorf("%q names %d sessions: %s. Give one by its tab.n or its pane id", ref, len(names), strings.Join(names, ", "))
}
