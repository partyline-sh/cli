package main

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// The session rows of the ctrl-\ menu as an invisible table: the marker and the phone, the number,
// the title, the folder, the model and the status, each column starting at the same cell in every
// row. A column is as wide as its widest value up to a maximum, so a list of short names is not
// padded out to a long one; … appears only where a value is cut.

const (
	menuNameMax   = 28
	menuDirMax    = 36
	menuModelMax  = 20
	menuStatusMax = 40
)

// menuTable is the widths of the columns; a width of 0 leaves that column out. status is the
// least the status keeps: it has every cell left at the end of the row.
type menuTable struct {
	num, name, dir, model, status int
	gap                           int // blank cells between two columns
}

// menuTableFor sizes the columns from the session rows among items, to fit w cells.
func menuTableFor(items []tmuxMenuItem, w int) menuTable {
	t := menuTable{num: 1, name: 8, gap: 3}
	for _, it := range items {
		if it.paneID == "" {
			continue
		}
		// Sized on the words in full, so the columns are where they were; a narrow row then has
		// the cells of the word "working" for the activity (menuRowStatusIn).
		color, _, status := menuRowStatus(gateStyle{}, it, surfaceMotion{})
		_, status = menuBoundaryStatus(gateStyle{}, it, surfaceMotion{}, color, status)
		t.num = max(t.num, runewidth.StringWidth(it.num))
		t.name = max(t.name, min(menuNameMax, menuWidth(it.label)))
		t.dir = max(t.dir, min(menuDirMax, menuWidth(tildeHome(it.dir))))
		t.model = max(t.model, min(menuModelMax, menuWidth(menuModelName(it))))
		t.status = max(t.status, min(menuStatusMax, menuWidth(status)))
	}
	// Too wide: the title, the folder and the model give up cells down to a width that still
	// reads, the status keeping all of its own; then the gaps narrow; then the folder goes, and
	// the model, when even at their least they do not fit; then every column gives up cells down
	// to its least, the widest first.
	t.shrink(w, menuTable{name: 14, dir: 16, model: 12, status: t.status})
	if t.width() > w {
		t.gap = 2
	}
	least := menuTable{name: 10, dir: 12, model: 8, status: min(t.status, 18)}
	atLeast := func() int {
		u := t
		u.name, u.dir, u.model, u.status = min(u.name, least.name), min(u.dir, least.dir), min(u.model, least.model), least.status
		return u.width()
	}
	if atLeast() > w {
		t.dir = 0
	}
	if atLeast() > w {
		t.model = 0
	}
	t.shrink(w, least)
	return t
}

// shrink takes a cell at a time from the column furthest above its floor until t fits w.
func (t *menuTable) shrink(w int, floor menuTable) {
	cols := []struct{ w, floor *int }{{&t.dir, &floor.dir}, {&t.name, &floor.name}, {&t.model, &floor.model}, {&t.status, &floor.status}}
	for t.width() > w {
		widest := -1
		for i, c := range cols {
			if *c.w > *c.floor && (widest < 0 || *c.w-*c.floor > *cols[widest].w-*cols[widest].floor) {
				widest = i
			}
		}
		if widest < 0 {
			return
		}
		*cols[widest].w--
	}
}

// width is the cells the table needs: every column and its gaps.
func (t menuTable) width() int {
	n := 2 + t.num + t.gap + t.name + t.gap + t.status
	for _, col := range []int{t.dir, t.model} {
		if col > 0 {
			n += col + t.gap
		}
	}
	return n
}

func menuWidth(v string) int { return runewidth.StringWidth(oneRow(chatSafe(v))) }

// compactSessionRow is one session in the table t: the marker in the status colour, the ☎ in the
// accent (the selected row's own colour when selected), the number, title, folder, model, status.
func compactSessionRow(st gateStyle, it tmuxMenuItem, selected bool, t menuTable, w int, motion ...surfaceMotion) string {
	var signal surfaceMotion
	if len(motion) > 0 {
		signal = motion[0]
	}
	color, marker, status := menuRowStatusIn(st, it, signal, w)
	if selected && marker == " " {
		marker = "▎"
	}
	paint := func(text, tint string, bold bool) string {
		style := st.fg(tint).Bold(bold)
		if selected {
			style = style.Background(lipgloss.Color(st.th.Raised))
		}
		return style.Render(text)
	}
	gap := strings.Repeat(" ", t.gap)
	nameColor := st.th.Muted
	if status != "" {
		nameColor = st.th.Text
	}
	// The phone is in the accent so it can be seen down the list; on the selected row it takes
	// the row's colour like everything else there.
	phone := st.fg(st.th.Focus).Render(menuPhoneGlyph(it, signal))
	if selected {
		phone = paint(menuPhoneGlyph(it, signal), color, false)
	}
	line := paint(marker, color, false) + phone + paint(runewidth.FillLeft(strings.TrimRight(menuCell(it.num, t.num), " "), t.num)+gap, color, false) +
		paint(menuCell(it.label, t.name)+gap, nameColor, status != "")
	if t.dir > 0 {
		line += paint(menuCell(tildeHome(it.dir), t.dir)+gap, st.th.Muted, false)
	}
	if t.model > 0 {
		line += paint(menuCell(menuModelName(it), t.model)+gap, st.th.Muted, false)
	}
	color, status = menuBoundaryStatus(st, it, signal, color, status) // the lock, after the name is drawn
	running := ""                                                     // "2 running · :3000", muted, after the state (tmux_menu_running.go)
	if remain := w - lipgloss.Width(line); remain > 0 {
		if it.running != "" {
			running = menuRunningCell(it, min(runewidth.StringWidth(it.running), remain/2))
		}
		if running != "" {
			remain -= runewidth.StringWidth(running) + 2
		}
		line += paint(menuCell(status, max(remain, 0)), color, false)
		if running != "" {
			line += paint("  "+running, st.th.Muted, false)
		}
	}
	return ansix.Truncate(line, w, "…")
}

// menuNarrow is the widest row that drops the word "working" to show what the session is doing:
// the row of an 80-column window.
const menuNarrow = 77

// menuRowStatusIn is menuRowStatus for a row w cells wide: "⠋ 37s · Running: go test" in a
// narrow one, where the word would leave no room for the activity.
func menuRowStatusIn(st gateStyle, it tmuxMenuItem, signal surfaceMotion, w int) (color, marker, status string) {
	color, marker, status = menuRowStatus(st, it, signal)
	if w <= menuNarrow && it.status == "active" && it.activity != "" {
		if strings.Contains(status, " working ·") { // no time to keep: "⠋ Running: go test"
			status = strings.Replace(status, " working ·", "", 1)
		} else {
			status = strings.Replace(status, " working", "", 1)
		}
	}
	return color, marker, status
}

// menuRowStatus is a session's state as its row says it: the colour, the marker and the words.
func menuRowStatus(st gateStyle, it tmuxMenuItem, signal surfaceMotion) (color, marker, status string) {
	color, marker = st.th.Muted, " "
	switch it.status {
	case "waiting":
		color, marker, status = st.th.Warning, "▌", "needs you"
		if !it.since.IsZero() && !it.since.After(time.Now()) {
			age := tabAge(time.Since(it.since))
			if it.observed {
				status += " · ≥" + age
			} else {
				status += " · asked " + age + " ago"
			}
		}
	case "active":
		spinner := tabSpinner[signal.frame%len(tabSpinner)]
		if signal.prefs.ASCII {
			spinner = string("|/-\\"[signal.frame%4])
		}
		color, status = st.th.Success, spinner+" working"
		if it.elapsed != "" {
			status += " " + it.elapsed
		} else if !it.since.IsZero() && !it.since.After(time.Now()) {
			status += " ≥" + tabAge(time.Since(it.since))
		}
		if it.activity != "" {
			status += " · " + it.activity
		}
	}
	return color, marker, status
}
