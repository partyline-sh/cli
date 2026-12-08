package main

import (
	"strings"

	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// How the task box is drawn, and how much of the window it takes.

// dispatchBoxHeight is the shortest window that draws the box in full.
const dispatchBoxHeight = 30

// bodyLayout is the list's body with room left for the task box: three rows in a window of
// dispatchBoxHeight rows or more where every row and every line of handed-off work still fits
// above it, one row where every row does, and none in a window the list already fills. m.items
// are the tab's own.
func (m menuModel) bodyLayout(st gateStyle, all []tmuxMenuItem, w, h int) (menuLayout, int) {
	if m.dispatchShown() {
		for _, rows := range []int{3, 1} {
			if rows == 3 && m.h < dispatchBoxHeight {
				continue
			}
			if lay := m.listLayout(st, all, w, h, rows); !lay.rowsCut && (rows == 1 || !lay.subsCut) {
				return lay, rows
			}
		}
	}
	return m.listLayout(st, all, w, h, 0), 0
}

// dispatchHint names the box's key among the list's keys when the box itself has no row.
func (m menuModel) dispatchHint(boxRows int) string {
	if !m.dispatchShown() || boxRows > 0 {
		return ""
	}
	return menuDispatchKey + " new task"
}

// dispatchWhere is the box's top line: the engine, the model, the folder and its branch.
func (m menuModel) dispatchWhere() string {
	model := m.disp.model
	if model == "" {
		model = sessionModelDefault
	}
	where := termSafe(m.disp.engine) + " · " + termSafe(shortModel(model)) + " · " + termSafe(tildeHome(m.disp.at))
	if m.disp.branch != "" {
		mark := "⎇ "
		if m.motion.prefs.ASCII {
			mark = "on "
		}
		where += " " + mark + termSafe(m.disp.branch)
	}
	if m.disp.worktree {
		where += " · in a new worktree"
	}
	return where
}

// widthTail is the end of s that fits in w cells, found in one pass from the end.
func widthTail(s string, w int) string {
	r := []rune(s)
	i, used := len(r), 0
	for i > 0 && used+runewidth.RuneWidth(r[i-1]) <= w {
		i--
		used += runewidth.RuneWidth(r[i])
	}
	return string(r[i:])
}

// dispatchInput is the line the task is typed on, w cells wide: the end of a draft longer than it.
func (m menuModel) dispatchInput(st gateStyle, w int) string {
	if !m.disp.focus && m.disp.draft == "" {
		return st.faint(runewidth.Truncate("❯ a task for a new session", w, "…"))
	}
	draft := m.disp.draft
	if m.disp.busy && draft == "" {
		draft = m.disp.sent
	}
	room := w - 4
	if m.disp.busy {
		room = w - 14 // "  starting…" after it
	}
	draft = widthTail(draft, max(room, 1))
	caret := ""
	switch {
	case m.disp.busy:
		caret = st.faint("  starting…")
	case m.disp.focus:
		caret = st.fg(st.th.Focus).Render("▏")
	}
	return st.fg(st.th.Focus).Bold(true).Render("❯ ") + st.text(draft) + caret
}

// dispatchBox is the box in n rows (3, or 1 for a short window), w cells wide.
func (m menuModel) dispatchBox(st gateStyle, w, n int) []string {
	if n == 1 {
		line := m.dispatchInput(st, w-1)
		if !m.disp.focus && m.disp.draft == "" {
			line = st.key(menuDispatchKey, "new task") + st.faint(runewidth.Truncate(": a session starts on it · "+m.dispatchWhere(), max(w-12, 0), "…"))
		}
		return []string{" " + line}
	}
	edge := st.fg(st.th.Rule)
	keys := menuDispatchKey + " type a task · ⏎ starts a session on it here"
	if m.disp.focus {
		edge = st.fg(st.th.Focus)
		worktree := "^W new worktree"
		if m.disp.worktree {
			worktree = "^W this folder"
		}
		keys = "⏎ start · ^F folder · ^E engine · ^O model · " + worktree + " · esc leave"
	}
	rule := func(left, right, label string) string {
		label = runewidth.Truncate(label, max(w-8, 0), "…")
		fill := max(w-6-runewidth.StringWidth(label), 0)
		return " " + edge.Render(left+"─ ") + st.muted(label) + edge.Render(" "+strings.Repeat("─", fill)+right)
	}
	input := m.dispatchInput(st, w-5)
	pad := strings.Repeat(" ", max(w-4-ansix.StringWidth(input), 0))
	return []string{
		rule("╭", "╮", "new session · "+m.dispatchWhere()),
		" " + edge.Render("│") + " " + input + pad + edge.Render("│"),
		rule("╰", "╯", keys),
	}
}

// menuTaskHeld is the hint line's notice while a task waits on text the person typed in the new
// session's prompt, "" when none does.
func menuTaskHeld(items []tmuxMenuItem, statuses menuStatuses) string {
	for _, it := range items {
		if it.paneID != "" && statuses[it.paneID].taskHeld {
			return "task waiting: the prompt of #" + it.num + " " + termSafe(it.label) + " has text in it; it is typed once the prompt is empty"
		}
	}
	return ""
}
