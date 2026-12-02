package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ansix "github.com/charmbracelet/x/ansi"
)

// All widths include borders and padding. These helpers compose terminal cells,
// rather than relying on byte lengths or wrapping an already composed screen.
func (m jobsTabModel) ink(s, color string) string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render(s)
}
func (m jobsTabModel) muted(s string) string { return m.ink(s, m.theme.Muted) }
func (m jobsTabModel) strong(s string) string {
	return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(m.theme.Text)).Render(s)
}
func jobsPad(s string, width int) string {
	s = ansix.Truncate(s, max(0, width), "…")
	return s + strings.Repeat(" ", max(0, width-ansix.StringWidth(s)))
}
func jobsWrap(lines []string, width int) []string {
	var out []string
	for _, line := range lines {
		out = append(out, strings.Split(ansix.Wrap(line, max(1, width), ""), "\n")...)
	}
	return out
}
func (m jobsTabModel) panel(title string, lines []string, width, height int) string {
	return m.panelBorder(title, lines, width, height, m.theme.Rule)
}
func (m jobsTabModel) panelBorder(title string, lines []string, width, height int, border string) string {
	inner := max(1, width-4)
	body := []string{}
	if title != "" {
		body = append(body, m.muted(title))
	}
	body = append(body, jobsWrap(lines, inner)...)
	if height > 0 {
		body = body[:min(len(body), max(0, height-2))]
		for len(body) < height-2 {
			body = append(body, "")
		}
	}
	rendered := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(border)).
		Background(lipgloss.Color(m.theme.Surface)).Padding(0, 1).Width(max(1, width)).Render(strings.Join(body, "\n"))
	// Nested foreground/badge styles end with a full reset. Restore the card's
	// background there, rather than leaving dark holes around styled text.
	base := ansix.Style{}.BackgroundColor(lipgloss.Color(m.theme.Surface)).String()
	rows := strings.Split(rendered, "\n")
	for i, row := range rows {
		row = strings.ReplaceAll(row, ansix.ResetStyle, ansix.ResetStyle+base)
		rows[i] = base + row + ansix.ResetStyle
	}
	return strings.Join(rows, "\n")
}
func jobsColumns(left, right string) []string {
	return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, left, "  ", right), "\n")
}
func (m jobsTabModel) badge(text, color string) string {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Background(lipgloss.Color(m.theme.Raised)).Padding(0, 1).Render(text)
}
func jobsBadgeRows(badges []string, width int) []string {
	var rows []string
	line := ""
	for _, badge := range badges {
		if line != "" && ansix.StringWidth(line)+1+ansix.StringWidth(badge) > width {
			rows = append(rows, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += ansix.Truncate(badge, width, "…")
	}
	if line != "" {
		rows = append(rows, line)
	}
	return rows
}
func (m jobsTabModel) tabs() string {
	var tabs []string
	for i, name := range []string{"1 Jobs", "2 Schedule", "3 Runs"} {
		s := m.muted(name)
		if i == m.tab {
			s = lipgloss.NewStyle().Bold(true).Underline(true).Foreground(lipgloss.Color(m.theme.Focus)).Render(name)
		}
		tabs = append(tabs, s)
	}
	return strings.Join(tabs, "   ")
}
func (m jobsTabModel) footer(s string) string {
	// Key names get the accent; the accompanying words stay quiet.
	var parts []string
	for _, part := range strings.Split(s, " · ") {
		key, rest, _ := strings.Cut(part, " ")
		parts = append(parts, m.ink(key, m.theme.Focus)+m.muted(" "+rest))
	}
	return strings.Join(parts, m.muted(" · "))
}
func (m jobsTabModel) screenView(header, body, footer []string) tea.View {
	width := max(1, m.w-4)
	lines := append([]string{}, header...)
	lines = append(lines, m.ink(strings.Repeat("─", width), m.theme.Rule))
	room := max(0, m.h-2-len(lines)-len(footer)-1)
	lines = append(lines, body[:min(len(body), room)]...)
	for len(lines) < m.h-2-len(footer)-1 {
		lines = append(lines, "")
	}
	lines = append(lines, m.ink(strings.Repeat("─", width), m.theme.Rule))
	for _, s := range footer {
		lines = append(lines, m.footer(s))
	}
	return m.frame(lines)
}
