package main

import (
	"strings"

	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// How the new-session form is drawn: a bordered panel over the lower middle of the Sessions
// list, which stays on screen behind it, faint. A window of 100x30 or more gets a panel 76 cells
// wide with blank rows around its parts; a smaller one a panel the list's width with fewer; one
// under 72 cells or 22 rows a compact form, a row to a field and short buttons. A window with no
// room for that draws no panel: the task is typed on the hint line (menuModel.View).

// dispatchPanel is the form as drawn: where it is, and what each of its lines is, for a click.
type dispatchPanel struct {
	x, y, w int
	lines   []string
	fields  []int     // the field each line belongs to, -1 for none
	opts    []int     // the engine each line of the open list is, -1 for none
	buttons [3][2]int // the cells of Start, Save and Cancel on their line, from the panel's left
}

// widgetPanel is the form for this window; false when the window has no room for it.
func (m menuModel) widgetPanel(st gateStyle) (dispatchPanel, bool) {
	full := min(max(m.w-3, 30)-1, m.w-2) // the task box's own width
	avail := m.h - 3                     // the rows above the rule and the keys
	if !m.disp.focus || full < 40 || avail < 8 {
		return dispatchPanel{}, false
	}
	pad, pw := 2, min(76, full)
	switch {
	case m.w < 72 || m.h < 22:
		pad, pw = 0, full
	case m.w < 100 || m.h < 30:
		pad, pw = 1, full
	}
	p := m.widgetLines(st, pw, pad, avail)
	for ; len(p.lines) > avail && pad > 0; pad-- {
		p = m.widgetLines(st, pw, pad-1, avail)
	}
	if len(p.lines) > avail {
		return dispatchPanel{}, false
	}
	p.w, p.x, p.y = pw, 2+(full-pw)/2, (avail-len(p.lines))*2/3
	return p, true
}

// widgetLines is the panel pw cells wide with pad blank rows around its parts (2, 1 or none).
func (m menuModel) widgetLines(st gateStyle, pw, pad, avail int) dispatchPanel {
	f := m.disp.form
	iw := pw - 4
	edge := st.fg(st.th.Focus)
	p := dispatchPanel{}
	raw := func(line string) {
		p.lines, p.fields, p.opts = append(p.lines, line), append(p.fields, -1), append(p.opts, -1)
	}
	add := func(field, opt int, content string) {
		content = ansix.Truncate(content, iw, "…")
		raw(edge.Render("│") + " " + content + strings.Repeat(" ", max(iw-ansix.StringWidth(content), 0)) + " " + edge.Render("│"))
		p.fields[len(p.fields)-1], p.opts[len(p.opts)-1] = field, opt
	}
	blank := func(least int) {
		if pad >= least {
			add(-1, -1, "")
		}
	}
	row := func(field int, label, value string) {
		add(field, -1, cursorLine(st, f.field == field, st.muted(runewidth.FillRight(label, 10))+value))
	}
	title := "New session"
	var notes []string
	if b := f.bound; b != nil && b.err != "" {
		notes = append(notes, st.fg(st.th.Warning).Render("  the boundaries could not be read: "+termSafe(b.err)))
	} else if b != nil {
		title = "New session in  " + m.lockGlyph() + termSafe(b.title)
		if pad > 0 {
			notes = append(notes, st.muted("  Only what the boundary allows is offered."))
		}
	}
	title = runewidth.Truncate(title, max(pw-6, 0), "…")
	raw(edge.Render("╭─ ") + st.fg(st.th.Text).Bold(true).Render(title) + edge.Render(" "+strings.Repeat("─", max(pw-5-runewidth.StringWidth(title), 0))+"╮"))
	blank(2)
	for _, n := range notes {
		add(-1, -1, n)
	}
	row(wfTask, "Task", m.widgetTask(st, iw-12))
	blank(1)
	row(wfEngine, "Engine", m.widgetChoice(st, wfEngine, termSafe(f.engine), "none a task can be typed into"))
	opts := m.widgetEngines()
	listed := 0
	if f.list {
		listed = len(opts)
	}
	// A compact form with no room for the list under its fields shows the list in their place.
	tight := pad == 0 && listed > 0 && 8+len(notes)+listed > avail
	if tight {
		listed = max(min(listed, avail-5-len(notes)), 1)
	}
	for i := min(max(f.listSel-listed/2, 0), len(opts)-listed); listed > 0; i, listed = i+1, listed-1 {
		add(wfEngine, i, m.widgetOpt(st, opts[i], i == f.listSel))
	}
	if !tight {
		row(wfModel, "Model", m.widgetModelValue(st))
		row(wfFolder, "Folder", m.widgetFolder(st))
		row(wfWorktree, "Worktree", m.widgetWorktree(st))
	}
	blank(1)
	labels := []string{"Start session", "Save settings", "Cancel"}
	gap := "   "
	if pad == 0 {
		labels, gap = []string{"Start", "Save", "Cancel"}, "  "
	}
	line, at := "  ", 4 // the border and its space, then the cursor's two cells
	for i, label := range labels {
		b := "[ " + label + " ]"
		if f.field == wfStart+i {
			b = st.fg(st.th.Focus).Bold(true).Render("▸ " + label + " ◂")
		} else {
			b = st.text(b)
		}
		p.buttons[i] = [2]int{at, at + ansix.StringWidth(b)}
		line, at = line+b+gap, at+ansix.StringWidth(b)+len(gap)
	}
	add(wfStart, -1, line)
	blank(2)
	raw(edge.Render("╰" + strings.Repeat("─", max(pw-2, 0)) + "╯"))
	return p
}

// over draws the panel on the screen's lines: the list behind it loses its colours, and the
// rule and the keys under it (the last three lines) stay as they are.
func (p dispatchPanel) over(st gateStyle, lines []string) []string {
	for i := 0; i < len(lines)-3; i++ {
		plain := ansix.Strip(lines[i])
		if i < p.y || i >= p.y+len(p.lines) {
			lines[i] = st.faint(plain)
			continue
		}
		left := "" // a panel the list's width leaves nothing of a row beside it, its cursor mark included
		if p.x > 2 {
			left = ansix.Truncate(plain, p.x, "")
		}
		left += strings.Repeat(" ", max(p.x-ansix.StringWidth(left), 0))
		right := ""
		if total := ansix.StringWidth(plain); total > p.x+p.w {
			right = ansix.TruncateLeft(plain, p.x+p.w, "")
			right = strings.Repeat(" ", max(total-p.x-p.w-ansix.StringWidth(right), 0)) + right
		}
		lines[i] = st.faint(left) + p.lines[i-p.y] + st.faint(right)
	}
	return lines
}
