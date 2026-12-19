package main

import (
	tea "charm.land/bubbletea/v2"
	"fmt"
	xansi "github.com/charmbracelet/x/ansi"
	"strings"
)

type askModel struct {
	body, comment                           string
	custom                                  []string // a card's action labels, when it is asked here
	review, editing                         bool
	q                                       panelQuestion
	style                                   gateStyle
	width, height, selected, scroll, answer int
}

func newAskModel(q panelQuestion) askModel {
	return askModel{q: q, style: gateStyle{tmuxTheme()}, width: 60, height: 20, answer: -1}
}
func (m askModel) Init() tea.Cmd { return nil }

type askLine struct {
	text   string
	choice int
}

func (m askModel) options() []string {
	if m.review {
		return []string{"Approve", "Request changes"}
	}
	if len(m.custom) > 0 {
		return m.custom
	}
	return m.q.options()
}
func (m askModel) lines() []askLine {
	w := max(1, m.width-4)
	var lines []askLine
	add := func(s string, choice int) {
		for _, l := range strings.Split(xansi.Hardwrap(s, w, false), "\n") {
			lines = append(lines, askLine{l, choice})
		}
	}
	add(m.q.Question, -1)
	add("", -1)
	if m.body != "" {
		for _, line := range strings.Split(m.body, "\n") {
			add(line, -1)
		}
		add("", -1)
	}
	if t := m.q.Table; t != nil {
		cellW := (w - 2*(len(t.Columns)-1)) / len(t.Columns)
		if cellW >= 8 {
			tableRow := func(c []string) string {
				a := make([]string, len(c))
				for i, v := range c {
					a[i] = panelPad(v, cellW)
				}
				return strings.TrimRight(strings.Join(a, "  "), " ")
			}
			add(tableRow(t.Columns), -1)
			add(strings.Repeat("─", w), -1)
			for _, r := range t.Rows {
				add(tableRow(r), -1)
			}
		} else {
			for _, r := range t.Rows {
				for i, s := range r {
					add(t.Columns[i]+"  "+s, -1)
				}
				add("", -1)
			}
		}
	}
	if m.q.Chart != nil {
		for _, s := range chartLines(*m.q.Chart, w) {
			add(s, -1)
		}
	}
	for i, s := range m.options() {
		prefix := "  "
		if i == m.selected {
			prefix = "› "
		}
		if m.q.Kind == "choices" || m.q.Kind == "yesno" || len(m.custom) > 1 {
			prefix += fmt.Sprintf("%d. ", i+1)
		}
		add(prefix+s, i)
	}
	return lines
}
func (m askModel) room() int { return max(1, m.height-3) }
func (m askModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch e := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = e.Width, e.Height
	case tea.MouseClickMsg:
		if e.Button == tea.MouseLeft && e.Y >= 1 && e.Y <= m.room() && e.X >= 2 && e.X < m.width-2 {
			lines := m.lines()
			i := e.Y - 1 + m.scroll
			if i < len(lines) && lines[i].choice >= 0 {
				m.answer = lines[i].choice
				return m, tea.Quit
			}
		}
	case tea.KeyPressMsg:
		if m.review && m.editing {
			switch e.String() {
			case "enter", "esc":
				m.editing = false
			case "backspace":
				r := []rune(m.comment)
				if len(r) > 0 {
					m.comment = string(r[:len(r)-1])
				}
			default:
				if e.Text != "" && panelText(e.Text, 2048) && len(m.comment)+len(e.Text) <= 2048 {
					m.comment += e.Text
				}
			}
			return m, nil
		}
		if m.review && e.String() == "c" {
			m.editing = true
			return m, nil
		}
		n := len(m.options())
		scrollOnly := n == 1
		delta := 0
		switch e.String() {
		case "esc", "ctrl+c":
			return m, tea.Quit
		case "enter":
			m.answer = m.selected
			return m, tea.Quit
		case "up":
			delta = -1
		case "down":
			delta = 1
		case "pgdown":
			m.scroll += m.room()
		case "pgup":
			m.scroll -= m.room()
		default:
			if len(e.Text) == 1 && e.Text[0] >= '1' && int(e.Text[0]-'1') < n && !scrollOnly {
				m.answer = int(e.Text[0] - '1')
				return m, tea.Quit
			}
		}
		if delta != 0 {
			if scrollOnly {
				m.scroll += delta
			} else {
				m.selected = (m.selected + delta + n) % n
				for i, l := range m.lines() {
					if l.choice == m.selected {
						if i < m.scroll {
							m.scroll = i
						} else if i >= m.scroll+m.room() {
							m.scroll = i - m.room() + 1
						}
						break
					}
				}
			}
		}
	}
	m.scroll = max(0, min(m.scroll, len(m.lines())-m.room()))
	return m, nil
}
func (m askModel) View() tea.View {
	lines := m.lines()
	start := min(m.scroll, max(0, len(lines)-m.room()))
	var b strings.Builder
	b.WriteByte('\n')
	for _, l := range lines[start:min(len(lines), start+m.room())] {
		label := l.text
		if l.choice == m.selected {
			label = m.style.fg(m.style.th.Focus).Bold(true).Render(label)
		}
		fmt.Fprintf(&b, "  %s\n", label)
	}
	help := "Enter select · Esc dismiss"
	if m.review {
		help = "Enter " + m.options()[m.selected] + " · ↑↓ choose · c comment · Esc dismiss"
		if m.comment != "" {
			help += " · " + m.comment
		}
		if m.editing {
			help = "Comment (Enter to keep): " + m.comment
		}
	}
	if len(lines) > m.room() {
		help += " · PgUp/PgDn scroll"
	}
	b.WriteString("  " + m.style.muted(panelFit(help, max(1, m.width-4))))
	v := tea.NewView(b.String())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
