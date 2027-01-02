package main

import (
	"errors"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// A launch from the Sessions list that a boundary refused is said with its way out, on two rows
// above the keys: what the boundary allows there, n to start a session it allows in it instead, e
// to edit its rules. Both
// keys work until the next key press, as a note lasts.

// noteRefused puts a boundary's refusal of msg's start on the hint line, with its way out.
func (m menuModel) noteRefused(msg dispatchDone) menuModel {
	var refusal *boundaryRefusal
	if m.act.bound == nil || !errors.As(msg.err, &refusal) || msg.dir == "" {
		return m
	}
	at := resolveDir(msg.dir)
	for _, g := range m.bui.groups {
		if !slices.ContainsFunc(g.Folders, func(f boundaryFolder) bool { return at == f.Path || pathUnder(at, f.Path) }) {
			continue
		}
		m.bui.refused = g.key()
		m.note = refusedNote(g, msg.engine, refusal)
		return m
	}
	return m
}

// refusedNote is the line: the refusal, what is allowed, and the two keys.
func refusedNote(g boundaryGroup, engine string, r *boundaryRefusal) string {
	instead := refusedInstead(g, engine)
	if instead == "" {
		instead = "a session it allows"
	}
	return "✗ not started  " + r.rule + ". Nothing was started.\n" +
		"  allowed there: " + policyText(g.EnginesMode, g.Engines, "engine") + " on " + policyText(g.ModelsMode, g.Models, "model") + "   n start " + instead + " there instead   e edit " + g.title() + "'s rules"
}

// refusedKey takes n and e while a refusal is shown; taken false hands the key on.
func (m menuModel) refusedKey(k tea.KeyPressMsg) (menuModel, tea.Cmd, bool) {
	key := m.bui.refused
	m.bui.refused = ""
	g, ok := m.groupByKey(key)
	if key == "" || !ok || m.bui.screen != bsNone {
		return m, nil, false
	}
	switch strings.TrimSpace(k.Text) {
	case "n":
		m.bui = menuBoundUI{groups: m.bui.groups, group: g.key()}
		m, cmd := m.openNew(bsNone)
		return m, cmd, true
	case "e":
		m.bui = menuBoundUI{groups: m.bui.groups, group: g.key()}
		m, cmd := m.openForm(&g, bsNone)
		return m, cmd, true
	}
	return m, nil, false
}

// refusedInstead is the engine a refusal offers to start instead: the one refused when g allows
// it (the model was the trouble), else g's first engine; "" when g allows none.
func refusedInstead(g boundaryGroup, engine string) string {
	if g.rules(boundaryFolder{}).allowsEngine(engine) {
		return engine
	}
	if choices := g.engineChoices(); len(choices) > 0 {
		return choices[0]
	}
	return ""
}
