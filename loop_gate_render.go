package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	uitheme "partyline.sh/partyline/internal/theme"
)

// How the popup draws a gateScreen: a status line, the heading, the sections, the choices with
// what each causes, and the keys. Every value goes through termSafe again as it is drawn; long
// values wrap with a hanging indent, and the whole body scrolls when taller than the popup.

func (m gateModel) screenView(st gateStyle, s *gateScreen) (string, string) {
	var keys string
	switch m.mode {
	case gateNote:
		keys = st.text("Reject with a note for the session:") + "\n" + m.note.View()
		if m.result != "" {
			keys += "\n" + st.warn(m.result)
		}
		keys += "\n" + st.key("⏎", "send") + "   " + st.key("esc", "cancel")
	case gateConfirm:
		keys = m.confirmPrompt(st)
	default:
		keys = m.screenKeys(st, s)
	}
	// A blank line between sections where everything fits; none where it would push the choices
	// below the popup's edge.
	body := m.screenBody(st, s, "\n")
	if lipgloss.Height(body) > max(m.h-4-lipgloss.Height(keys), 3) {
		body = m.screenBody(st, s, "")
	}
	return body, keys
}

func (m gateModel) screenBody(st gateStyle, s *gateScreen, gap string) string {
	w := max(m.w-4, 40)
	var b strings.Builder
	b.WriteString(m.statusLine(st, s, w) + "\n\n")
	b.WriteString(st.fg(st.th.Text).Bold(true).Render(lipgloss.NewStyle().Width(w).Render(termSafe(s.Heading))) + "\n")
	for _, sec := range s.Sections {
		b.WriteString(gap + st.section(sec.Title) + "\n" + st.lines(sec.Lines, w) + "\n")
	}
	if len(s.Choices) > 0 {
		b.WriteString(gap + st.section(gateWhatToDo) + "\n")
		for _, c := range s.Choices {
			b.WriteString(st.choice(c, w) + "\n")
		}
	}
	body := strings.TrimRight(b.String(), "\n")
	if m.result != "" && m.mode != gateNote && m.mode != gateConfirm {
		body += "\n\n" + st.text(m.result)
	}
	return body
}

// statusLine is "● needs you · 1 of 2 waiting" on the left and where the item is on the right.
func (m gateModel) statusLine(st gateStyle, s *gateScreen, w int) string {
	colour := st.th.Colour(uitheme.NeedsYou)
	left := "● " + s.Status
	if s.Status == "stopped" {
		colour = st.th.Colour(uitheme.Failed)
	} else {
		left += fmt.Sprintf(" · %d of %d waiting", m.sel+1, len(m.runs))
	}
	l, r := st.fg(colour).Bold(true).Render(left), st.faint(termSafe(s.Where))
	gap := w - lipgloss.Width(l) - lipgloss.Width(r)
	if gap < 2 {
		return l + "\n" + r
	}
	return l + strings.Repeat(" ", gap) + r
}

// screenKeys is the footer: v, ↑↓, esc, then the item's own keys (s, x, notes).
func (m gateModel) screenKeys(st gateStyle, s *gateScreen) string {
	var keys []string
	rest := s.Footer
	if len(rest) > 0 && rest[0].Key == "v" {
		keys, rest = append(keys, st.key("v", rest[0].Label)), rest[1:]
	}
	if len(m.runs) > 1 {
		keys = append(keys, st.key("↑↓", "other waiting items"))
	}
	esc := "decide later"
	if s.Status == "stopped" {
		esc = "back"
	}
	keys = append(keys, st.key("esc", esc))
	for _, c := range rest {
		keys = append(keys, st.key(c.Key, termSafe(c.Label)))
	}
	return strings.Join(keys, "   ")
}

// lines draws a section's lines: labelled ones in two columns with a hanging indent, sentences
// across the width.
func (s gateStyle) lines(ls []gateLine, w int) string {
	labelled := false
	for _, l := range ls {
		labelled = labelled || l.Label != ""
	}
	out := make([]string, len(ls))
	for i, l := range ls {
		text := termSafe(l.Text)
		switch {
		case l.Code:
			text = s.code(text)
		case l.Warn:
			text = s.warn(text)
		default:
			text = s.text(text)
		}
		if labelled {
			out[i] = s.row(termSafe(l.Label), text, w)
		} else {
			out[i] = lipgloss.NewStyle().Width(w).Render(text)
		}
	}
	return strings.Join(out, "\n")
}

// choice is one row of WHAT TO DO: the key, the label in bold, who suggests it, and under them the
// line saying what it causes. A suggested row is drawn in the success colour; it is never
// selected for the person, who still presses its key and types the code.
func (s gateStyle) choice(c gateChoice, w int) string {
	labelColour, lineColour := s.th.Text, s.th.Muted
	if c.Suggested != "" {
		labelColour, lineColour = s.th.Success, s.th.Success
	}
	head := s.fg(s.th.Focus).Bold(true).Render(termSafe(c.Key)) + "  " + s.fg(labelColour).Bold(true).Render(termSafe(c.Label))
	if c.Suggested != "" {
		head += s.fg(s.th.Success).Render("  · " + termSafe(c.Suggested))
	}
	const indent = 3
	head = lipgloss.NewStyle().Width(w).Render(head)
	if c.Line == "" {
		return head
	}
	line := lipgloss.NewStyle().Width(max(w-indent, 20)).Render(s.fg(lineColour).Render(termSafe(c.Line)))
	return head + "\n" + lipgloss.JoinHorizontal(lipgloss.Top, strings.Repeat(" ", indent), line)
}

// gateDetailText is the v screen: for a dispute the finding's evidence first, then the full brief;
// otherwise the full brief alone. All of it is text from the session or reviewers: each line goes
// through termSafe.
func gateDetailText(st gateStyle, r *loopRun, in gateInfo, w int) string {
	lines := strings.Split(latestBrief(r), "\n")
	for i, l := range lines {
		lines[i] = termSafe(l)
	}
	brief := renderMarkdown(strings.Join(lines, "\n"), "", max(w, 20))
	if r.State != loopAwaitYou || in.dispute.ID == "" {
		return brief
	}
	t := in.dispute
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", st.section("The finding "+termSafe(t.ID)))
	fmt.Fprintf(&b, "%s\n", st.row("where", fmt.Sprintf("%s:%d", termSafe(t.File), t.Line), w))
	fmt.Fprintf(&b, "%s\n\n", st.row("code", st.code(strings.TrimSpace(termSafe(t.Quote))), w))
	fmt.Fprintf(&b, "%s\n", st.section(termSafe(t.Engine)+" says"))
	fmt.Fprintf(&b, "%s\n", st.row("problem", st.text(termSafe(t.Claim)), w))
	for _, kv := range [][2]string{{"trigger", t.Trigger}, {"expected", t.Expected}, {"observed", t.Observed}, {"requirement", t.Requirement}} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "%s\n", st.row(kv[0], termSafe(kv[1]), w))
		}
	}
	fmt.Fprintf(&b, "%s\n\n", st.row("fix", termSafe(t.Fix), w))
	if t.Dispute != "" {
		fmt.Fprintf(&b, "%s\n", st.section("The builder says"))
		fmt.Fprintf(&b, "%s\n\n", st.row("why not", st.text(termSafe(t.Dispute)), w))
	}
	fmt.Fprintf(&b, "%s\n%s", st.section("Full brief"), brief)
	return b.String()
}
