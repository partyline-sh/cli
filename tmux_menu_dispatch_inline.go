package main

import (
	"github.com/mattn/go-runewidth"
)

// What is open under a field of the form, as lines: the engine list, the model list, the reason
// a typed model id was not taken, or the Folder input's menu. All of them are drawn alike: the
// cursor's ▸, a ● on what the form holds and a ○ on the rest, under the field's value.

const inlineIndent = "            " // the field labels' width: a list starts under the value

// formInline is the open list. rows are its choices, sel the one with the cursor; head and tail
// are lines over and under them that are no choice.
type formInline struct {
	field      int // -1 when nothing is open
	head, tail []string
	rows       []string
	sel        int
	limit      int // the most rows shown at once, 0 for all
}

// want is the lines the rows take when nothing is short: all of them, or limit and the count.
func (in formInline) want() int {
	if in.limit > 0 && len(in.rows) > in.limit {
		return in.limit + 1
	}
	return len(in.rows)
}

// listWindow is which of n rows show in room lines with the cursor on sel: all of them, or the
// ones around the cursor with the last line left for the count of the others.
func listWindow(n, sel, room int) (from, shown, more int) {
	if n <= room {
		return 0, n, 0
	}
	shown = min(max(room-1, 1), n)
	from = min(max(sel-shown/2, 0), n-shown)
	return from, shown, n - shown
}

// inlineLimit is the most rows a model list or a folder menu shows at once in this window.
func (m menuModel) inlineLimit() int {
	switch {
	case m.h < 22:
		return 4
	case m.h < 30:
		return 6
	}
	return 8
}

// inlineRow is one choice: on has the cursor, held is what the form holds, and a faint row
// cannot be taken.
func inlineRow(st gateStyle, on, held, faint bool, name, after string) string {
	mark, dot := "  ", "○ "
	if on {
		mark = st.fg(st.th.Focus).Bold(true).Render("▸ ")
	}
	if held {
		dot = "● "
	}
	if faint {
		return inlineIndent + mark + st.faint(dot+name+after)
	}
	return inlineIndent + mark + st.text(dot+name) + st.muted(after)
}

// widgetInline is what is open under a field, iw cells wide.
func (m menuModel) widgetInline(st gateStyle, iw int) formInline {
	f := m.disp.form
	in := formInline{field: -1}
	warn := func(s string) string {
		return inlineIndent + "  " + st.fg(st.th.Warning).Render(runewidth.Truncate(termSafe(s), max(iw-14, 0), "…"))
	}
	switch {
	case f.list:
		in.field, in.sel = wfEngine, f.listSel
		for i, o := range m.widgetEngines() {
			in.rows = append(in.rows, m.widgetOpt(st, o, i == f.listSel, iw))
		}
	case f.models:
		in.field, in.sel, in.limit = wfModel, f.modelSel, m.inlineLimit()
		for i, id := range m.modelRows() {
			name, after := termSafe(id), ""
			switch id {
			case "":
				name = "default"
			case modelOther:
				name = "other…"
			}
			if src := m.modelSource(id); src != "" {
				after = "  " + src
			}
			in.rows = append(in.rows, inlineRow(st, i == f.modelSel, id == f.model, false, name, after))
		}
		if _, asked := m.disp.offers[f.engine]; !asked {
			in.tail = append(in.tail, inlineIndent+"  "+st.faint("loading…"))
		}
	case f.typing:
		if in.field = wfModel; f.why != "" {
			in.head = append(in.head, warn(f.why))
		}
	case f.folder.on:
		e := f.folder
		in.field, in.sel, in.limit = wfFolder, e.sel, m.inlineLimit()
		if f.why != "" {
			in.head = append(in.head, warn(f.why))
		}
		for i, r := range e.rows {
			after, name := "", termSafe(r.label)
			if r.follow {
				after = "  " + termSafe(r.tag)
			} else {
				name += "/"
			}
			switch {
			case r.branch != "":
				after += "  " + m.branchMark() + termSafe(r.branch)
			case r.repo:
				after += "  git"
			}
			if r.tag != "" && !r.follow {
				after += "  " + termSafe(r.tag)
			}
			in.rows = append(in.rows, inlineRow(st, i == e.sel, !r.follow && r.path == f.at && f.dir != "" || r.follow && f.dir == "", false, name, after))
		}
		switch {
		case e.note != "":
			in.tail = append(in.tail, inlineIndent+"  "+st.faint(runewidth.Truncate(termSafe(e.note), max(iw-14, 0), "…")))
		case len(e.rows) == 0 && e.wait:
			in.tail = append(in.tail, inlineIndent+"  "+st.faint("loading…"))
		case len(e.rows) == 0 && f.why == "":
			in.tail = append(in.tail, inlineIndent+"  "+st.faint("no folder matches: ⏎ takes the path as typed"))
		}
	}
	return in
}
