package main

import (
	"io"
	"strings"
)

// boundaryActs is what managing the boundaries reads and does: the `ptln boundary` commands'
// own functions, the sessions open now, and the menu's relaunch and close. The ctrl-\ menu, the
// `ptln boundary show|move|restart|close` commands and the web page all go through one set
// (boundary_manage*.go), so they say and do the same. boundaryActions is the real set; a test
// stands in.
type boundaryActs struct {
	repair    func(g boundaryGroup, rule string) (string, error) // checks the empty rule under the save lock
	groups    func() []boundaryGroup
	problem   func() error                                                        // the boundaries file cannot be used; nil when it can
	root      func(dir string) (string, error)                                    // the folder `boundary add` would declare
	declare   func(dir string, g boundaryGroup) (string, error)                   // add <dir> --to <name>
	create    func(name string, flags map[string]string) (string, error)          // new <name>
	edit      func(g boundaryGroup, flags map[string]string) (string, error)      // edit, and what it printed
	rmFolder  func(path string) (string, error)                                   // rm <dir>
	rmGroup   func(g boundaryGroup) (string, error)                               // rm --boundary <name>
	member    func(folder string, g boundaryGroup) func(dir string) (bool, error) // boundaryJoinMember
	fresh     func() []tmuxMenuItem                                               // the rows and their state, read now
	restart   func(it tmuxMenuItem, model string) error
	close     func(it tmuxMenuItem) error
	models    func(engine string) []string          // what the engine lists on this machine
	mcpOffers func(dir string) []mcpOffer           // the MCP servers a session in dir would be given
	start     func(dir, engine, model string) error // runs after the menu has closed
	launch    func(dir, engine, model string) error // starts at once and says why not (the web page)
	reload    func() []tmuxMenuItem                 // the rows, read again after a change
}

// boundaryActions is the set on this machine: the `ptln boundary`
// commands' own functions, the menu's relaunch (reattach) and close, and `ptln new`'s start.
func boundaryActions() *boundaryActs {
	run := func(do func(out io.Writer) error) (string, error) {
		var out strings.Builder
		err := do(&out)
		return out.String(), err
	}
	return &boundaryActs{
		repair: func(g boundaryGroup, rule string) (string, error) {
			return run(func(out io.Writer) error { return boundaryRepairRule(g, rule, out) })
		},
		groups: func() []boundaryGroup { return loadBoundaries().groups },
		problem: func() error {
			if set := loadBoundaries(); set.broken != nil {
				return set.problem()
			}
			return nil
		},
		root: func(dir string) (string, error) {
			path, _, err := boundaryRoot(dir)
			return path, err
		},
		declare: func(dir string, g boundaryGroup) (string, error) {
			return run(func(out io.Writer) error {
				return boundaryAdd(dir, map[string]string{"--to": g.Name}, strings.NewReader(""), out)
			})
		},
		create: func(name string, flags map[string]string) (string, error) {
			return run(func(out io.Writer) error { return boundaryNew(name, flags, out) })
		},
		edit: func(g boundaryGroup, flags map[string]string) (string, error) {
			return run(func(out io.Writer) error {
				if g.Name == "" && len(g.Folders) == 1 { // an older boundary with no name: by its folder
					return boundaryEdit(g.Folders[0].Path, flags, out)
				}
				return boundaryEditNamed(g.Name, flags, out)
			})
		},
		rmFolder: func(path string) (string, error) {
			return run(func(out io.Writer) error { return boundaryRm(path, out) })
		},
		rmGroup: func(g boundaryGroup) (string, error) {
			return run(func(out io.Writer) error {
				if g.Name == "" && len(g.Folders) == 1 {
					return boundaryRm(g.Folders[0].Path, out)
				}
				return boundaryRmNamed(g.Name, out)
			})
		},
		member: boundaryJoinMember,
		fresh: func() []tmuxMenuItem {
			items := tmuxMenuItems()
			applyMenuStatuses(items, tmuxSessionStatuses(items))
			return items
		},
		restart:   menuRestart,
		close:     menuClose,
		models:    func(engine string) []string { return boundaryModels(engine) },
		mcpOffers: mcpOffersIn,
		start:     menuStartIn,
		launch:    func(dir, engine, model string) error { _, err := boundaryLaunch(dir, engine, model); return err },
		reload:    tmuxMenuItems,
	}
}

// menuStartIn starts a new session the way `ptln new <engine> <dir> --model <model>` does, once
// the menu has closed. tmuxMerge asks the boundary before it starts anything; a refusal is said on
// the status line and in the notice window.
var menuStartIn = func(dir, engine, model string) error {
	target, err := boundaryLaunch(dir, engine, model)
	if err != nil {
		tmuxSay("not started: " + firstLineOf(err.Error()))
		return nil
	}
	return tmuxFocus(target)
}

// boundaryLaunch starts a session the way `ptln new <engine> <dir> --model <model>` does and
// returns its pane, or why it was not started (a *boundaryRefusal when the boundary refused it).
// It focuses nothing: the menu does that, the web page does not.
func boundaryLaunch(dir, engine, model string) (string, error) {
	spec, err := newSessionSpec(engine, dir, "", "", "", false, true, 0)
	if err == nil && model != "" {
		spec, err = startOnModel(spec, model)
	}
	if err != nil {
		return "", err
	}
	target, err := boundaryMerge([]Spec{spec})
	if one, ok := err.(launchRefusals); ok && len(one) == 1 {
		err = one[0] // one session asked for: its own refusal, so a caller can tell a boundary's
	}
	return target, err
}

// The tmux process boundary; tests capture the production launcher here.
var boundaryMerge = tmuxMerge
