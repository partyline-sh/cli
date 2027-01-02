package main

import "strings"

// After the form saves: back to the boundary's screen it was opened from, with what the save
// warned of (the running sessions `ptln boundary edit` lists as not kept from the boundaries).

// backToDetail returns to the edited boundary's screen, found again by its name or first folder;
// screen bsNone when it is not there any more.
func (m menuModel) backToDetail(f boundForm, name string) menuModel {
	for _, g := range m.bui.groups {
		if strings.EqualFold(g.Name, name) || len(g.Folders) > 0 && f.edit != nil && len(f.edit.Folders) > 0 && g.Folders[0].Path == f.edit.Folders[0].Path {
			m.bui.screen, m.bui.group, m.bui.sel = bsDetail, g.key(), 0
			return m
		}
	}
	m.bui.screen = bsNone
	return m
}

// uncoveredIn is uncoveredSessions' list in what a command printed, as one line; "" when none.
func uncoveredIn(printed string) string {
	names := uncoveredList(printed)
	if len(names) == 0 {
		return ""
	}
	return "Not kept from the boundaries until restarted: " + strings.Join(names, "; ") + " (" + shiftKey("R") + " on a boundary's screen)"
}

// uncoveredList is the sessions uncoveredSessions listed in what a command printed.
func uncoveredList(printed string) []string {
	_, list, ok := strings.Cut(printed, uncoveredHead+":\n")
	if !ok {
		return nil
	}
	var names []string
	for _, line := range strings.Split(list, "\n") {
		if !strings.HasPrefix(line, "  ") {
			break
		}
		names = append(names, strings.TrimSpace(line))
	}
	return names
}

// saveWarnings preserves both command warnings when returning from the form.
func saveWarnings(printed string) string {
	var warnings []string
	for _, line := range strings.Split(printed, "\n") {
		if strings.HasPrefix(line, "The boundaries file now holds a boundary with ") {
			warnings = append(warnings, line)
		}
	}
	if warn := uncoveredIn(printed); warn != "" {
		warnings = append(warnings, warn)
	}
	return strings.Join(warnings, " ")
}
