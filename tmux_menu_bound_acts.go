package main

import (
	"io"
	"strings"
)

// menuBoundActions is what the boundary screens do on this machine: the `ptln boundary`
// commands' own functions, the menu's relaunch (reattach) and close, and `ptln new`'s start.
func menuBoundActions() *menuBoundActs {
	run := func(do func(out io.Writer) error) (string, error) {
		var out strings.Builder
		err := do(&out)
		return out.String(), err
	}
	return &menuBoundActs{
		groups: func() []boundaryGroup { return loadBoundaries().groups },
		root: func(dir string) (string, error) {
			path, _, err := boundaryRoot(dir)
			return path, err
		},
		declare: func(dir string, g boundaryGroup) (string, error) {
			return run(func(out io.Writer) error {
				return boundaryAdd(dir, map[string]string{"--to": g.Name}, strings.NewReader(""), out)
			})
		},
		create: func(name string, flags map[string]string) error { return boundaryNew(name, flags, io.Discard) },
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
		restart: menuRestart,
		close:   menuClose,
		models:  func(engine string) []string { return boundaryModels(engine) },
		start:   menuStartIn,
		reload:  tmuxMenuItems,
	}
}

// menuStartIn starts a new session the way `ptln new <engine> <dir> --model <model>` does, once
// the menu has closed. tmuxMerge asks the boundary before it starts anything; a refusal is said on
// the status line and in the notice window.
var menuStartIn = func(dir, engine, model string) error {
	spec, err := newSessionSpec(engine, dir, "", "", "", false, true, 0)
	if err == nil && model != "" {
		spec, err = startOnModel(spec, model)
	}
	if err != nil {
		tmuxSay("not started: " + firstLineOf(err.Error()))
		return nil
	}
	target, err := tmuxMerge([]Spec{spec})
	if err != nil {
		tmuxSay("not started: " + firstLineOf(err.Error()))
		return nil
	}
	return tmuxFocus(target)
}
