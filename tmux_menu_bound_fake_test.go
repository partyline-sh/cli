package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// fakeBound records what the screens asked for.
type fakeBound struct {
	calls   []string
	groups  []boundaryGroup
	failOn  string         // a call that returns an error
	rows    []tmuxMenuItem // what fresh reads; nil for the fixture's
	then    []tmuxMenuItem // what fresh reads from its second read on, when set: the sessions changed
	reads   int
	printed string            // what edit prints
	flags   map[string]string // what the last create or edit was given
	mcp     []mcpOffer        // what the engines' MCP configuration offers
}

// fakeMember is the plan's membership on the fixture's paths: a folder and what is under it.
func fakeMember(folder string, _ boundaryGroup) func(string) (bool, error) {
	return func(dir string) (bool, error) { return dir == folder || strings.HasPrefix(dir, folder+"/"), nil }
}

func (f *fakeBound) acts() *boundaryActs {
	rec := func(s string) error {
		f.calls = append(f.calls, s)
		if f.failOn != "" && strings.HasPrefix(s, f.failOn) {
			return fmt.Errorf("refused by the test")
		}
		return nil
	}
	return &boundaryActs{
		groups: func() []boundaryGroup { return f.groups },
		root: func(dir string) (string, error) {
			return strings.TrimSuffix(strings.TrimSuffix(dir, "/sub"), "/api"), nil
		},
		declare: func(dir string, g boundaryGroup) (string, error) {
			return "", rec("declare " + dir + " --to " + g.Name)
		},
		create: func(name string, flags map[string]string) (string, error) {
			return "", rec(fmt.Sprintf("new %s engines=%s models=%s default=%s", name, flags["--engines"], flags["--models"], flags["--default-model"]))
		},
		edit: func(g boundaryGroup, flags map[string]string) (string, error) {
			f.flags = flags
			return f.printed, rec(fmt.Sprintf("edit %s name=%s engines=%s models=%s default=%s", g.Name, flags["--name"], flags["--engines"], flags["--models"], flags["--default-model"]))
		},
		rmFolder: func(path string) (string, error) { return "folder removed: " + path, rec("rm " + path) },
		rmGroup: func(g boundaryGroup) (string, error) {
			return "boundary removed: " + g.Name, rec("rm --boundary " + g.Name)
		},
		member: fakeMember,
		fresh: func() []tmuxMenuItem {
			if f.reads++; f.then != nil && f.reads > 1 {
				return f.then
			}
			if f.rows != nil {
				return f.rows
			}
			return fixItems()
		},
		restart: func(it tmuxMenuItem, model string) error { return rec("restart " + it.num + " on " + model) },
		close:   func(it tmuxMenuItem) error { return rec("close " + it.num) },
		models: func(engine string) []string {
			if engine == "opencode" {
				return []string{"acme/secure-large", "acme/secure-small", "acme/standard"}
			}
			return nil
		},
		start:     func(dir, engine, model string) error { return rec("start " + dir + " " + engine + " " + model) },
		mcpOffers: func(string) []mcpOffer { return f.mcp },
		reload:    func() []tmuxMenuItem { return nil },
	}
}

// boundMenu is the fixture's menu at w x h, opened on origin.
func boundMenu(t *testing.T, w, h int, origin string, groups []boundaryGroup) (menuModel, *fakeBound) {
	t.Helper()
	motionEnv(t)
	f := &fakeBound{groups: groups}
	m := newMenuModel(fixItems(), origin, menuActions{focus: func(string) {}, goBack: func(string) {}, pick: func(tmuxMenuItem) error { return nil }}).withBoundaries(f.acts())
	nm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return nm.(menuModel), f
}

// boundPress is menuPress with the keys the boundary screens also take, and the messages the
// command it returns sends, run as the program would (the models an engine lists, a change's end).
func boundPress(m menuModel, keys ...string) menuModel {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		default:
			mm, cmd := menuPress(m, k)
			m = runBoundCmd(mm, cmd)
			continue
		}
		nm, cmd := m.Update(msg)
		m = runBoundCmd(nm.(menuModel), cmd)
	}
	return m
}

// runBoundCmd delivers the boundary screens' own messages; any other command (the session scan, a
// quit) is not run.
func runBoundCmd(m menuModel, cmd tea.Cmd) menuModel {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m = runBoundCmd(m, c)
		}
		return m
	}
	if bm, ok := msg.(boundMsg); ok {
		nm, next := m.Update(bm)
		if _, done := bm.(boundDone); done {
			return nm.(menuModel) // the scan it starts is not run
		}
		return runBoundCmd(nm.(menuModel), next)
	}
	return m
}

func typeText(m menuModel, s string) menuModel {
	for _, r := range s {
		nm, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = nm.(menuModel)
	}
	return m
}
