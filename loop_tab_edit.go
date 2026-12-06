package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type tabLoopEditor struct {
	view                   loopEditView
	brief                  string
	labels, values         []string
	field                  int
	typing, review, saving bool
	scroll                 int
	err                    string
}
type tabLoopEditLoaded struct {
	view loopEditView
	err  error
}
type tabLoopBriefEdited struct {
	text string
	err  error
}
type tabLoopEditSaved struct{ err error }

func tabEditID(r tabRow) string {
	if r.RunID != "" {
		return r.RunID
	}
	return fmt.Sprintf("plan-%s-%d", r.BatchID, r.PlanStep)
}
func (m tabModel) openLoopEdit() tea.Cmd {
	r, ok := m.current()
	if !ok || r.Section != tabNeedsYou && r.Section != tabPlanned {
		return nil
	}
	id := tabEditID(r)
	return func() tea.Msg { view, err := loopEditRead(id); return tabLoopEditLoaded{view, err} }
}
func newTabLoopEditor(view loopEditView) *tabLoopEditor {
	e := &tabLoopEditor{view: view, brief: view.Brief}
	e.labels = []string{"Builder"}
	e.values = []string{strings.Join(configBuilders(view.Config), " → ")}
	for i, slot := range view.Config.Reviewers {
		e.labels = append(e.labels, fmt.Sprintf("Reviewer %d", i+1))
		e.values = append(e.values, strings.Join(slot, " → "))
	}
	failover := "Off"
	if view.Config.Failover {
		failover = "On"
	}
	disputes := view.Config.Disputes
	if disputes == "" {
		disputes = "ask"
	}
	e.labels = append(e.labels, "Failover", "Disputes", "Arbiter")
	e.values = append(e.values, failover, disputes, view.Config.Arbiter)
	return e
}
func (e tabLoopEditor) draft() (loopEditDraft, error) {
	raw, _ := json.Marshal(e.view.Config)
	var config loopConfig
	_ = json.Unmarshal(raw, &config)
	specs := func(s string) []string {
		var out []string
		for _, v := range strings.Split(strings.ReplaceAll(s, "->", "→"), "→") {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	if e.values[0] == "" {
		config.Builder = nil
	} else {
		config.Builder, _ = json.Marshal(specs(e.values[0]))
	}
	for i := range config.Reviewers {
		config.Reviewers[i] = specs(e.values[i+1])
	}
	n := len(e.values)
	config.Failover = e.values[n-3] == "On"
	config.Disputes = e.values[n-2]
	config.Arbiter = e.values[n-1]
	if err := config.validate(); err != nil {
		return loopEditDraft{}, err
	}
	if err := briefIsText(e.brief); err != nil {
		return loopEditDraft{}, err
	}
	if err := validateBrief(e.brief); err != nil {
		return loopEditDraft{}, err
	}
	return loopEditDraft{Brief: e.brief, Config: &config}, nil
}

func (m tabModel) updateLoopEditor(msg tea.Msg) (tea.Model, tea.Cmd) {
	e := m.editor
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = v.Width, v.Height
	case tabLoopBriefEdited:
		if v.err != nil {
			e.err = v.err.Error()
		} else {
			if err := briefIsText(v.text); err != nil {
				e.err = err.Error()
			} else {
				e.brief = v.text
			}
		}
		e.review = false
	case tabLoopEditSaved:
		if v.err != nil {
			e.err = v.err.Error()
			e.saving = false
			e.review = false
		} else {
			m.editor = nil
			m.deleteNote = "Saved. Changed work remains waiting for approval."
			m.load()
			m.selectCard()
		}
	case tea.KeyPressMsg:
		if e.saving {
			return m, nil
		}
		key := v.String()
		if e.typing {
			switch key {
			case "enter", "esc":
				e.typing = false
			case "ctrl+u":
				e.values[e.field] = ""
			case "backspace":
				r := []rune(e.values[e.field])
				if len(r) > 0 {
					e.values[e.field] = string(r[:len(r)-1])
				}
			default:
				if v.Text != "" {
					e.values[e.field] += v.Text
				}
			}
			return m, nil
		}
		if e.review {
			if key == "down" {
				e.scroll++
				return m, nil
			}
			if key == "up" {
				e.scroll = max(0, e.scroll-1)
				return m, nil
			}
			if key == "esc" {
				e.review = false
				return m, nil
			}
			if key == "enter" {
				draft, err := e.draft()
				if err != nil {
					e.err = err.Error()
					return m, nil
				}
				e.saving = true
				id, fp := e.view.ID, e.view.Fingerprint
				return m, func() tea.Msg { return tabLoopEditSaved{loopEditSave(id, fp, draft)} }
			}
			return m, nil
		}
		switch key {
		case "esc":
			m.editor = nil
		case "up":
			e.field = max(0, e.field-1)
		case "down", "tab":
			e.field = (e.field + 1) % len(e.values)
		case "enter":
			e.typing = true
		case "left", "right":
			var choices []string
			switch e.labels[e.field] {
			case "Failover":
				choices = []string{"Off", "On"}
			case "Disputes":
				choices = []string{"ask", "arbiter"}
			default:
				choices = append(choices, e.values[e.field])
				for _, engine := range e.view.Models {
					choices = append(choices, engine)
				}
			}
			at := 0
			for i, v := range choices {
				if v == e.values[e.field] {
					at = i
					break
				}
			}
			delta := 1
			if key == "left" {
				delta = -1
			}
			e.values[e.field] = choices[(at+delta+len(choices))%len(choices)]
		case "b":
			cmd, path, err := chatEditorCmd(e.brief)
			if err != nil {
				e.err = err.Error()
				break
			}
			return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
				defer os.Remove(path)
				if err != nil {
					return tabLoopBriefEdited{err: err}
				}
				b, err := os.ReadFile(path)
				if len(b) > 64<<10 {
					return tabLoopBriefEdited{err: fmt.Errorf("brief must be under 64 KiB")}
				}
				return tabLoopBriefEdited{string(b), err}
			})
		case "ctrl+s":
			if _, err := e.draft(); err != nil {
				e.err = err.Error()
			} else {
				e.err = ""
				e.review = true
			}
		}
	}
	return m, nil
}

func (m tabModel) loopEditorView() tea.View {
	e := m.editor
	keys := screenKeys{esc: "cancel"}
	if e.review {
		keys.esc = "back to the editor"
	}
	j := m.jobsFrame(keys, false) // the editor's fields take the letters
	width := max(1, m.w-4)
	header := []string{j.strong("Edit loop") + "   " + j.muted(e.view.ID+" · "+e.view.State)}
	var body []string
	if e.review {
		body = append(body, j.strong("Review changes"), j.muted("Saving leaves the loop waiting or queued; it does not start it."), "")
		old := newTabLoopEditor(e.view)
		for i, label := range e.labels {
			body = append(body, j.muted(label+": ")+termSafe(old.values[i])+j.muted(" → ")+termSafe(e.values[i]))
		}
		body = append(body, "", j.strong("Previous brief"))
		body = append(body, jobsWrap(strings.Split(e.view.Brief, "\n"), width)...)
		body = append(body, "", j.strong("Proposed brief"))
		body = append(body, jobsWrap(strings.Split(termSafeLines(e.brief), "\n"), width)...)
	} else {
		settings := []string{}
		for i, label := range e.labels {
			label = j.muted(label)
			value := termSafe(e.values[i])
			if value == "" {
				value = "(not set)"
			}
			if i == e.field {
				label = j.ink("› "+e.labels[i], j.theme.Focus)
				if e.typing {
					value += "▏"
				}
			}
			settings = append(settings, label, value, "")
		}
		settings = append(settings, j.muted("↑/↓ field · ←/→ cycle"), j.muted("enter edit · b full brief"))
		if width >= 100 {
			leftWidth := (width - 2) * 2 / 3
			rightWidth := width - leftWidth - 2
			height := max(8, m.h-17)
			brief := jobsWrap(strings.Split(termSafeLines(e.brief), "\n"), max(1, leftWidth-4))
			brief = brief[:min(len(brief), max(1, height-5))]
			brief = append(brief, "", j.ink("b", j.theme.Focus)+j.muted(" open full brief in $EDITOR"))
			body = jobsColumns(j.panel("BRIEF", brief, leftWidth, height), j.panelBorder("THIS STEP", settings, rightWidth, height, j.theme.Focus))
		} else {
			body = strings.Split(j.panel("SETTINGS", settings, width, 0), "\n")
		}
	}
	if e.err != "" {
		body = append([]string{j.ink(e.err, j.theme.Warning), ""}, body...)
	}
	body = append(body, "", j.ink("Changed work needs approval. Saving does not start or resume it.", j.theme.Warning))
	footer := "b brief in $EDITOR · ↑/↓ field · ←/→ choice · enter edit · ctrl+s review changes · esc cancel"
	if e.review {
		body = body[min(e.scroll, max(0, len(body)-1)):]
		footer = "↑/↓ scroll comparison · enter save edits · esc back to editor"
	}
	if e.saving {
		footer = "Saving…"
	}
	v := j.screenView(header, body, []string{footer})
	v.AltScreen = true
	return v
}

func tabEditTarget(row tabRow) string {
	if row.RunID != "" {
		return row.RunID
	}
	if row.PlanStep > 0 {
		return fmt.Sprintf("plan-%s-%d", row.BatchID, row.PlanStep)
	}
	return ""
}
