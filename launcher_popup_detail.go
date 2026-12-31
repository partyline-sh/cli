package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
)

// The right-hand column of All sessions: what the highlighted row is, in the order someone
// deciding whether to open it asks. Scrolled from dTop while the column has focus.

func launcherDetailLines(a *aiMenu, st gateStyle, w, room int) []string {
	var lines []string
	switch r := a.curRow(); {
	case len(a.view) == 0 || r == nil:
		lines = nil
	case r.proj == oldProjectsKey && r.header():
		lines = launcherOldSummary(a, st, w)
	case r.header():
		lines = launcherProjectSummary(a, st, *r, w)
	default:
		lines = launcherSessionDetail(a, st, a.view[r.sessIdx], w)
	}
	a.dLen = len(lines)
	if a.dTop >= len(lines) {
		return nil
	}
	return lines[a.dTop:min(len(lines), a.dTop+room)]
}

// launcherField is a detail row: its label in the quiet colour, then its value.
func launcherField(st gateStyle, label, value string, w int) string {
	return ansix.Truncate(st.faint(fmt.Sprintf("%-9s", label))+value, w, "…")
}

// launcherSessionDetail is a session: its name and whether it runs, engine and model, where it
// is and whether its work is committed, when it started and was last active, how big it is, then
// its first prompt and the latest of the conversation.
func launcherSessionDetail(a *aiMenu, st gateStyle, s aiSession, w int) []string {
	d := detailFor(s)
	name := a.displayTitle(s)
	if name == "" {
		name = "only partyline's messages"
	}
	status := ""
	switch {
	case s.Status == "waiting":
		status = st.fg(st.th.Warning).Render("● needs you")
	case a.live[s.ID] || s.Status == "active":
		status = st.fg(st.th.Success).Render("● running")
	}
	head := st.fg(st.th.Text).Bold(true).Render(ansix.Truncate(termSafe(name), max(w-ansix.StringWidth(status)-2, 1), "…"))
	if status != "" {
		head += strings.Repeat(" ", max(w-ansix.StringWidth(head)-ansix.StringWidth(status), 2)) + status
	}
	engine := launcherEngine(st, s.Tool, 0)
	if model := shortModel(d.Model); model != "" {
		engine += st.muted(" · " + model)
	}
	lines := []string{head, ansix.Truncate(engine, w, "…"), ""}

	folder := "no path recorded"
	if s.Cwd != "" {
		folder = tildeHome(s.Cwd)
	}
	lines = append(lines, launcherField(st, "folder", st.text(folder), w))
	// Resuming runs the engine against THAT home's config (its logins, its MCP wiring), so it is
	// named in full rather than left to the glyph on the row.
	if s.root != "" {
		lines = append(lines, launcherField(st, "home", st.text(tildeHome(s.root))+st.faint(" · resumes with HOME set here"), w))
	}
	switch {
	case d.Gone:
		lines = append(lines, launcherField(st, "branch", st.fg(st.th.Danger).Render("the folder is gone")+st.faint(" · ⏎ recovers it"), w))
	case d.Branch != "" || d.Dirty > 0:
		branch := st.text(d.Branch)
		if d.Dirty > 0 {
			branch += st.fg(st.th.Warning).Render(fmt.Sprintf("  %d uncommitted", d.Dirty))
		}
		lines = append(lines, launcherField(st, "branch", strings.TrimSpace(branch), w))
	}
	now := a.clock()
	if !d.Started.IsZero() {
		started := d.Started.Local().Format("Jan 2")
		if d.Started.Year() != now.Year() {
			started = d.Started.Local().Format("Jan 2 2006")
		}
		if days := int(now.Sub(d.Started).Hours() / 24); days == 1 {
			started += st.muted(" · 1 day")
		} else if days > 1 {
			started += st.muted(fmt.Sprintf(" · %d days", days))
		}
		lines = append(lines, launcherField(st, "started", st.text(started), w))
	}
	active := agoText(humanAgeAt(s.LastActive, now))
	lines = append(lines, launcherField(st, "active", st.text(active), w))
	var size []string
	if d.Tokens > 0 {
		tokens := humanTokens(d.Tokens) + " tokens"
		if d.TokensPartial {
			tokens = "~" + tokens
		}
		size = append(size, st.text(tokens))
	}
	if d.Size > 0 {
		size = append(size, st.muted(humanSize(d.Size)))
	}
	if len(size) > 0 {
		lines = append(lines, launcherField(st, "size", strings.Join(size, st.muted(" · ")), w))
	}

	if first := strings.TrimSpace(d.First); first != "" && !a.untitled(s) {
		lines = append(lines, "", st.fg(st.th.Muted).Bold(true).Render("FIRST PROMPT"))
		for _, line := range wrap(termSafe(first), w, 2) {
			lines = append(lines, st.muted(line))
		}
	}
	latest := d.Recent
	if len(latest) == 0 && d.Last != "" && d.Last != d.First {
		latest = []recentMsg{{Role: "assistant", Text: d.Last}}
	}
	if len(latest) > 0 {
		lines = append(lines, "", st.fg(st.th.Muted).Bold(true).Render("LATEST"))
	}
	for _, msg := range latest {
		who, text := st.faint("agent  "), st.muted
		switch msg.Role {
		case "user":
			who, text = st.fg(st.th.Focus).Bold(true).Render("you    "), st.text
		case "tool", "tool_use", "tool_result":
			who = st.faint("tool   ")
		}
		for i, line := range wrap(termSafe(msg.Text), w-7, 3) {
			if i > 0 {
				who = "       "
			}
			lines = append(lines, who+text(line))
		}
	}
	return lines
}

// launcherProjectSummary is what a project row shows: where it is, how many sessions, how many
// are running or waiting, and what was last used.
func launcherProjectSummary(a *aiMenu, st gateStyle, r treeRow, w int) []string {
	n, live, waiting := 0, 0, 0
	var last aiSession
	for j := range a.view {
		s := a.view[j]
		if !rowMember(r, &s) {
			continue
		}
		n++
		if a.live[s.ID] || s.Status == "active" {
			live++
		}
		if s.Status == "waiting" {
			waiting++
		}
		if s.LastActive.After(last.LastActive) {
			last = s
		}
	}
	name := projLabel(r.proj)
	if r.group {
		name += " worktrees"
	}
	out := []string{st.fg(st.th.Text).Bold(true).Render(ansix.Truncate(name, w, "…")), "",
		launcherField(st, "folder", st.text(tildeHome(r.proj)), w),
		launcherField(st, "sessions", st.text(fmt.Sprint(n)), w)}
	if live+waiting > 0 {
		out = append(out, launcherField(st, "live", st.text(fmt.Sprintf("%d running · %d need you", live, waiting)), w))
	}
	if n > 0 {
		out = append(out, launcherField(st, "last", st.text(agoText(humanAge(last.LastActive))+" · "+a.displayTitle(last)), w))
	}
	return out
}

// launcherOldSummary names the projects folded under the old projects' row, with when each was
// last used.
func launcherOldSummary(a *aiMenu, st gateStyle, w int) []string {
	out := []string{st.fg(st.th.Text).Bold(true).Render(ansix.Truncate("Not used in over 30 days", w, "…")), ""}
	for _, k := range a.old {
		out = append(out, ansix.Truncate(st.muted(fmt.Sprintf("%-5s", humanAge(a.projectLastUsed(k))))+st.text(projLabel(k)), w, "…"))
	}
	return out
}

// tildeHome is a path with the person's home written as ~.
func tildeHome(path string) string {
	if home, err := os.UserHomeDir(); err == nil && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// projectLastUsed is the newest use of any session of a project in view.
func (m *aiMenu) projectLastUsed(proj string) time.Time {
	var newest time.Time
	for _, s := range m.view {
		if s.projKey() == proj && m.lastUsed(s).After(newest) {
			newest = m.lastUsed(s)
		}
	}
	return newest
}

// agoText is an age as a sentence fragment: "5m ago", but "now" and "?" as they are.
func agoText(age string) string {
	if age == "now" || age == "?" {
		return age
	}
	return age + " ago"
}
