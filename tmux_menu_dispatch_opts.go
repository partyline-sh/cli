package main

import (
	"path/filepath"
	"slices"
)

// What the form's fields offer: the engines a task can be typed into, the models the new-session
// flow lists for the engine, and, in a data boundary's folder, only what the boundary allows.

// dispatchBound is the data boundary a folder is in, as the form needs it.
type dispatchBound struct {
	title string
	rules boundary
	err   string // the boundaries could not be read: the launch check refuses, and says why
}

// dispatchBoundFor is the boundary dir is in on this machine.
func dispatchBoundFor(dir string) *dispatchBound {
	b, err := boundaryForCached(dir)
	switch {
	case err != nil:
		return &dispatchBound{err: firstLineOf(err.Error())}
	case b == nil:
		return nil
	}
	title := b.Label
	if title == "" {
		title = filepath.Base(b.Path)
	}
	return &dispatchBound{title: title, rules: *b}
}

// rules is the boundary's rules, nil when the folder is in none or they could not be read.
func (f dispatchForm) rules() *boundary {
	if f.bound == nil || f.bound.err != "" {
		return nil
	}
	return &f.bound.rules
}

// dispatchOpt is one engine in the form's list; why says what keeps a task from it, "" when
// nothing does.
type dispatchOpt struct{ name, why string }

// Why an engine in the list cannot be taken; ⏎ on it says the whole reason (menuDispatchActs.refuse).
const (
	dispatchNoTask      = "no way to hand it a first message"
	dispatchNoTaskShort = "no first message"
)

// widgetEngines is the engine list: the new-session flow's engines, or the boundary's own.
func (m menuModel) widgetEngines() []dispatchOpt {
	d := m.act.dispatch
	names := d.engines()
	if r := m.disp.form.rules(); r != nil {
		names = r.engineChoices()
	}
	opts := make([]dispatchOpt, 0, len(names))
	for _, name := range names {
		o := dispatchOpt{name: name}
		if d.refuse(name) != "" {
			o.why = dispatchNoTask
		}
		opts = append(opts, o)
	}
	return opts
}

// widgetStartable is the engines of the list a task can start on.
func (m menuModel) widgetStartable() []string {
	var out []string
	for _, o := range m.widgetEngines() {
		if o.why == "" {
			out = append(out, o.name)
		}
	}
	return out
}

// widgetModels is what the Model field offers, in its list and to ←/→: the engine's default
// first, then what the engine lists, the models it was used with, its aliases, and a model typed
// in the list's last row. In a boundary it is what the boundary's new-session screen offers
// (boundaryOffers), with no engine default. opencode's interactive session takes no model from
// partyline: it starts on the one its project's opencode.json names (boundary_opencode.go).
func (m menuModel) widgetModels() []string {
	f := m.disp.form
	listed := m.disp.offers[f.engine]
	if f.engine == "opencode" {
		return []string{""} // its own choice, in a boundary or out of one (widgetModelValue)
	}
	if r := f.rules(); r != nil {
		return boundaryOffers(*r, f.engine, listed)
	}
	known := m.disp.known[f.engine]
	out := []string{""}
	for _, id := range slices.Concat(listed, known.used, known.aliases, []string{f.model}) {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// widgetSnap brings the engine and the model to something the folder's list offers: a choice
// made outside a boundary is not carried into one.
func (m menuModel) widgetSnap() menuModel {
	f := &m.disp.form
	if able := m.widgetStartable(); !slices.Contains(able, f.engine) {
		f.engine, f.model = "", ""
		if len(able) > 0 {
			f.engine = able[0]
		}
	}
	if models := m.widgetModels(); !slices.Contains(models, f.model) {
		f.model = ""
		if len(models) > 0 {
			f.model = models[0]
		}
	}
	return m
}

func (m menuModel) widgetSetEngine(name string) menuModel {
	if f := &m.disp.form; name != f.engine {
		f.engine, f.model = name, ""
	}
	return m.widgetSnap()
}

func (m menuModel) widgetCycleEngine(by int) menuModel {
	able := m.widgetStartable()
	if len(able) == 0 {
		return m
	}
	at := max(slices.Index(able, m.disp.form.engine), 0)
	return m.widgetSetEngine(able[(at+by+len(able))%len(able)])
}

func (m menuModel) widgetCycleModel(by int) menuModel {
	models := m.widgetModels()
	if len(models) == 0 {
		return m
	}
	at := max(slices.Index(models, m.disp.form.model), 0)
	m.disp.form.model = models[(at+by+len(models))%len(models)]
	return m
}

// worktreeNeedsRepo says why the worktree switch is off in dir.
func worktreeNeedsRepo(dir string) string {
	return "a new worktree needs a git repository, and " + tildeHome(dir) + " is not in one"
}
