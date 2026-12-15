package main

import (
	"strings"
	"testing"
	"time"

	ansix "github.com/charmbracelet/x/ansi"
)

const foldBoilerplate = "# AGENTS.md instructions for /projects/compound"

// foldMenu is a launcher over sessions with a fixed clock and every project expanded.
func foldMenu(t *testing.T, now time.Time, all ...aiSession) *aiMenu {
	t.Helper()
	old := ageNow
	ageNow = func() time.Time { return now }
	oldCache := detailCache
	detailCache = map[string]*aiDetail{}
	t.Cleanup(func() { ageNow, detailCache = old, oldCache })
	a := &aiMenu{all: all, meta: map[string]sessMeta{}, live: map[string]bool{}, collapsed: map[string]bool{}, w: 120, h: 43, now: func() time.Time { return now }}
	for _, s := range all {
		a.collapsed[s.projKey()] = false
	}
	a.applyFilter()
	return a
}

func foldSession(id, tool, dir, title string, age time.Duration, now time.Time) aiSession {
	return aiSession{ID: id, Tool: tool, Cwd: dir, Title: title, LastActive: now.Add(-age)}
}

// foldRows is the tree as text, one row a line.
func foldRows(a *aiMenu) string {
	st := gateStyle{a.motion.theme()}
	return ansix.Strip(strings.Join(launcherListLines(a, st, 70, 100), "\n"))
}

func TestLauncherNamesBoilerplateSessionsUntitled(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	a := foldMenu(t, now,
		foldSession("c1", "codex", "/projects/compound", foldBoilerplate, time.Hour, now),
		foldSession("c2", "codex", "/projects/compound", "CODEX Compound", 2*time.Hour, now),
		foldSession("k1", "claude", "/projects/compound", foldBoilerplate, 3*time.Hour, now),
	)
	if !a.untitled(a.all[0]) || a.displayTitle(a.all[0]) != "untitled" {
		t.Errorf("a Codex session titled by its boilerplate is %q", a.displayTitle(a.all[0]))
	}
	if a.untitled(a.all[1]) || a.untitled(a.all[2]) {
		t.Error("a titled session, or another engine's, was called untitled")
	}
	// A name given here wins, and the search still finds the session by what the store holds.
	a.meta["c1"] = sessMeta{Name: "Compound setup"}
	if a.untitled(a.all[0]) || a.displayTitle(a.all[0]) != "Compound setup" {
		t.Errorf("a named session is still untitled: %q", a.displayTitle(a.all[0]))
	}
	a.query = "agents.md"
	a.applyFilter()
	if len(a.view) != 2 {
		t.Errorf("searching the stored title found %d sessions, want 2", len(a.view))
	}
}

func TestLauncherFoldsRunsOfUntitledSessions(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	sessions := []aiSession{foldSession("named", "codex", "/projects/compound", "CODEX Compound", time.Minute, now)}
	for i, id := range []string{"u1", "u2", "u3", "u4", "u5"} {
		sessions = append(sessions, foldSession(id, "codex", "/projects/compound", foldBoilerplate, time.Duration(5+i)*24*time.Hour, now))
	}
	sessions = append(sessions, foldSession("last", "claude", "/projects/compound", "only later", 20*24*time.Hour, now))
	a := foldMenu(t, now, sessions...)

	rows := foldRows(a)
	if len(a.rows) != 4 || !strings.Contains(rows, "5d   codex    untitled  + 4 more untitled") {
		t.Fatalf("five untitled sessions in a row did not fold into one:\n%s", rows)
	}
	if strings.Contains(rows, "[") || strings.Contains(rows, "AGENTS.md") {
		t.Errorf("brackets or boilerplate in the rows:\n%s", rows)
	}
	// The folded row is its first session; → shows the rest and stays on it.
	a.cursor = 2
	if s := a.selected(); s == nil || s.ID != "u1" || a.rows[2].more != 4 {
		t.Fatalf("the folded row is %+v", a.rows[2])
	}
	a.handleKey([]byte("\x1b[C"))
	if s := a.selected(); len(a.rows) != 8 || s == nil || s.ID != "u1" || a.focusR {
		t.Fatalf("→ on the folded row: %d rows, selected %v, detail focused %v", len(a.rows), s, a.focusR)
	}
	if strings.Contains(foldRows(a), "more untitled") {
		t.Error("still folded after →")
	}

	// A running, pinned or marked session is never folded away, and a search shows what it finds.
	b := foldMenu(t, now, sessions...)
	b.live["u3"] = true
	b.applyFilter()
	if rows := foldRows(b); !strings.Contains(rows, "● ") || strings.Count(rows, "untitled") < 3 {
		t.Errorf("a running untitled session was folded away:\n%s", rows)
	}
	c := foldMenu(t, now, sessions...)
	c.query = "codex"
	c.applyFilter()
	if rows := foldRows(c); strings.Contains(rows, "more untitled") {
		t.Errorf("a search folded its matches:\n%s", rows)
	}
	// A session reached by id (a refresh keeping the selection) is unfolded to be shown.
	d := foldMenu(t, now, sessions...)
	d.selectByID("u4")
	if s := d.selected(); s == nil || s.ID != "u4" {
		t.Errorf("selecting a folded session by id landed on %v", s)
	}
}

func TestLauncherFoldsProjectsNotUsedInAMonth(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	sessions := []aiSession{
		foldSession("a", "claude", "/projects/assetdesk", "Partyline Original", time.Minute, now),
		foldSession("b", "claude", "/projects/landfinder", "LANDFINDER", 29*day, now),
		foldSession("c", "claude", "/projects/old-one", "First old", 31*day, now),
		foldSession("d", "codex", "/projects/old-two", "Second old", 75*day, now),
	}
	a := foldMenu(t, now, sessions...)
	delete(a.collapsed, "/projects/old-one")
	a.applyFilter()
	rows := foldRows(a)
	if !strings.HasSuffix(rows, "▸ 2 more projects, last used over 30 days ago") || strings.Contains(rows, "old-one") || !strings.Contains(rows, "landfinder") {
		t.Fatalf("the two old projects did not fold under one last row:\n%s", rows)
	}
	// The row expands like a project: the old ones are still there.
	a.cursor = len(a.rows) - 1
	if a.selected() != nil || !a.rows[a.cursor].header() {
		t.Fatal("the fold row is not a header row")
	}
	st := gateStyle{a.motion.theme()}
	if side := ansix.Strip(strings.Join(launcherDetailLines(a, st, 40, 20), "\n")); !strings.Contains(side, "old-one") || !strings.Contains(side, "old-two") {
		t.Errorf("the fold row does not name what it holds:\n%s", side)
	}
	a.handleKey([]byte("x")) // not a project: nothing to bulk delete
	if a.confirmBulk != nil {
		t.Fatal("x on the old projects' row opened a delete")
	}
	a.handleKey([]byte("\r"))
	rows = foldRows(a)
	if !strings.Contains(rows, "▾ 2 projects last used over 30 days ago") || !strings.Contains(rows, "old-one") || !strings.Contains(rows, "old-two") {
		t.Fatalf("⏎ did not expand the old projects:\n%s", rows)
	}

	// One old project is not worth a row; another order, a search, or something pinned shows them.
	one := foldMenu(t, now, sessions[:3]...)
	if rows := foldRows(one); strings.Contains(rows, "more projects") || !strings.Contains(rows, "old-one") {
		t.Errorf("a single old project folded:\n%s", rows)
	}
	for name, change := range map[string]func(*aiMenu){
		"oldest first": func(m *aiMenu) { m.sort = sortOldest },
		"a search":     func(m *aiMenu) { m.query = "old" },
		"a pin":        func(m *aiMenu) { m.meta["c"] = sessMeta{Pinned: true}; m.meta["d"] = sessMeta{Pinned: true} },
	} {
		m := foldMenu(t, now, sessions...)
		change(m)
		m.applyFilter()
		if rows := foldRows(m); strings.Contains(rows, "more projects") {
			t.Errorf("%s still folds the old projects:\n%s", name, rows)
		}
	}
	// A session in a folded project, reached by id, brings its project back into view.
	m := foldMenu(t, now, sessions...)
	m.selectByID("d")
	if s := m.selected(); s == nil || s.ID != "d" {
		t.Errorf("selecting a session of an old project landed on %v", s)
	}
}

func TestLauncherRowsDotOnlyRunningSessions(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	a := foldMenu(t, now,
		foldSession("run", "claude", "/projects/assetdesk", "Partyline Original", 0, now),
		foldSession("wait", "codex", "/projects/assetdesk", "Needs an answer", time.Minute, now),
		foldSession("idle", "antigravity", "/projects/assetdesk", "Reply with exactly: ok", 75*24*time.Hour, now),
	)
	a.live["run"] = true
	a.all[1].Status = "waiting"
	a.meta["run"] = sessMeta{Pinned: true}
	a.applyFilter()
	st := gateStyle{a.motion.theme()}
	rows := strings.Split(ansix.Strip(strings.Join(launcherListLines(a, st, 70, 100), "\n")), "\n")
	want := []string{
		"▾ assetdesk",
		"  ● now  claude ★ Partyline Original",
		"  ● 1m   codex    Needs an answer",
		"    75d  agy      Reply with exactly: ok",
	}
	for i, w := range want {
		if i >= len(rows) || strings.TrimRight(rows[i], " ") != w {
			t.Errorf("row %d is %q, want %q", i, rows[i], w)
		}
	}
	// Green while it works, the warning colour while it waits on you.
	raw := launcherListLines(a, st, 70, 100)
	if !strings.Contains(raw[1], st.fg(st.th.Success).Render("●")) || !strings.Contains(raw[2], st.fg(st.th.Warning).Render("●")) {
		t.Errorf("dot colours:\n%q\n%q", raw[1], raw[2])
	}
}

func TestLauncherDetailIsShort(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	a := foldMenu(t, now,
		foldSession("run", "claude", "/projects/assetdesk", "Partyline Original", 0, now),
		foldSession("u1", "codex", "/projects/assetdesk", foldBoilerplate, time.Hour, now),
	)
	a.live["run"] = true
	a.applyFilter()
	detailCache["run"] = &aiDetail{Branch: "main", Dirty: 12, Model: "claude-opus-4-8", Started: now.Add(-186 * 24 * time.Hour), Tokens: 102_000, TokensPartial: true, Size: 1610612736, Messages: 400,
		First:  "let's talk about digital asset mgmt for AI image generation. AI models can make great images but nobody can find them again afterwards, so this is about that.",
		Recent: []recentMsg{{Role: "user", Text: "don't need to save tokens now"}, {Role: "assistant", Text: "Understood. I'll build things myself from here and only use Codex where it is the better tool for the job at hand, such as review."}},
		MCP:    []string{"github"}, Skills: []string{"review"}}
	detailCache["u1"] = &aiDetail{First: foldBoilerplate, Dirty: -1}
	st := gateStyle{a.motion.theme()}
	a.cursor = 1
	got := strings.Split(ansix.Strip(strings.Join(launcherDetailLines(a, st, 44, 40), "\n")), "\n")
	want := []string{
		"Partyline Original                 ● running",
		"claude · opus 4.8",
		"",
		"folder   /projects/assetdesk",
		"branch   main  12 uncommitted",
		"started  Jun 2 · 186 days",
		"active   now",
		"size     ~102k tokens · 1.5 GB",
		"",
		"FIRST PROMPT",
		"let's talk about digital asset mgmt for AI",
	}
	for i, w := range want {
		if i >= len(got) || got[i] != w {
			t.Fatalf("detail row %d is %q, want %q\n%s", i, got[min(i, len(got)-1)], w, strings.Join(got, "\n"))
		}
	}
	all := strings.Join(got, "\n")
	if !strings.Contains(all, "LATEST\nyou    don't need to save tokens now\nagent  Understood.") {
		t.Errorf("the latest of the conversation:\n%s", all)
	}
	for _, gone := range []string{"mcp", "skills", "messages", "location", "github"} {
		if strings.Contains(all, gone) {
			t.Errorf("the detail still lists %q:\n%s", gone, all)
		}
	}
	for _, line := range got {
		if ansix.StringWidth(line) > 44 {
			t.Errorf("a detail row of %d cells in 44: %q", ansix.StringWidth(line), line)
		}
	}
	// An untitled session has no prompt of its own to show: not the boilerplate.
	a.cursor = 2
	if side := ansix.Strip(strings.Join(launcherDetailLines(a, st, 44, 40), "\n")); !strings.HasPrefix(side, "untitled") || strings.Contains(side, "AGENTS.md") {
		t.Errorf("an untitled session's detail:\n%s", side)
	}
}

// A session whose opening turn was a skill's body has nothing of the person's to list it by, on
// any engine.
func TestLauncherNamesSkillBodySessionsUntitled(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	a := foldMenu(t, now,
		foldSession("k1", "claude", "/projects/bluehaven", "Base directory for this skill: /Users/x/.claude/skills/acmehost", time.Hour, now),
		foldSession("k2", "claude", "/projects/bluehaven", "Bluehaven briefing", 2*time.Hour, now),
	)
	if !a.untitled(a.all[0]) || a.displayTitle(a.all[0]) != "untitled" {
		t.Errorf("a session titled by a skill body is %q", a.displayTitle(a.all[0]))
	}
	if a.untitled(a.all[1]) {
		t.Error("a titled session was called untitled")
	}
}

func TestAgoText(t *testing.T) {
	for age, want := range map[string]string{"now": "now", "?": "?", "5m": "5m ago", "3d": "3d ago"} {
		if got := agoText(age); got != want {
			t.Errorf("agoText(%q) = %q, want %q", age, got, want)
		}
	}
}
