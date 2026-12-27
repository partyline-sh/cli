package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	eng "partyline.sh/partyline/internal/engine"
)

// The model a session is started on. Partyline sets it (`ptln new --model`, the model step of
// ctrl-\ n), writes the engine's own flag for it, and records it on the launch Spec, so every
// later launch of that session can put it back and a caller can check which model a session was
// started on. The per-engine flag lives in internal/engine (Spec.ModelFlags).
//
// The rule every launch keeps: a spec with a LaunchModel is started with exactly that model on
// its argv, or it is not started. Nothing here falls back to "start it anyway".

// checkSessionModel refuses a model id, or an engine that cannot take one, before anything is
// created or launched.
func checkSessionModel(tool, model string) error {
	_, err := eng.WithSessionModel(tool, nil, model)
	return err
}

// startOnModel records model on a spec and puts the engine's flag for it on the argv.
//
// With no model asked for, the argv is read instead: a model flag typed into it by hand (the
// menu's custom flags) becomes the recorded model, so there is one source of truth. An argv that
// sets a model in a way partyline cannot read (eng.UnmanagedModel) is left alone and nothing is
// recorded; the engine picks, as it does when no model is named at all.
func startOnModel(spec Spec, model string) (Spec, error) {
	if len(spec.Argv) == 0 {
		return spec, nil
	}
	program := filepath.Base(spec.Argv[0])
	if model == "" {
		typed, ok := eng.ArgvModelIn(spec.Dir, program, spec.Argv)
		if !ok {
			return spec, nil
		}
		model = typed
	}
	argv, err := eng.WithSessionModelIn(spec.Dir, program, spec.Argv, model)
	if err != nil {
		return spec, err
	}
	spec.Argv, spec.LaunchModel = argv, model
	return spec, nil
}

// withLaunchModel puts a spec that carries its model back on it: a restored workspace, a reopened
// session, a fork, a reattach. A model flag typed by hand into the saved argv gives way to the
// recorded one. The error names the session; a caller that gets one must not start the spec.
func withLaunchModel(spec Spec) (Spec, error) {
	if spec.LaunchModel == "" {
		return spec, nil
	}
	out, err := startOnModel(spec, spec.LaunchModel)
	if err != nil {
		return spec, fmt.Errorf("not starting %s: %w", specName(spec), err)
	}
	return out, nil
}

// specName is what a refusal calls a session: its label, else its key, else its program.
func specName(sp Spec) string {
	switch {
	case sp.Label != "":
		return fmt.Sprintf("%q", sp.Label)
	case sp.Key != "":
		return "session " + sp.Key
	case len(sp.Argv) > 0:
		return filepath.Base(sp.Argv[0])
	}
	return "the session"
}

// launchRefusals is what tmuxMerge returns when nothing could be opened because every session
// asked for was refused. One error per session, each naming it.
type launchRefusals []error

func (r launchRefusals) Error() string {
	lines := make([]string, len(r))
	for i, err := range r {
		lines[i] = err.Error()
	}
	return strings.Join(lines, "\n")
}

// reportLaunchRefused tells the person which sessions were not started, where they will see it:
// stderr for a command in a terminal, and a notice window (notice.go) for someone in the mux or
// about to attach. A variable so tests can read it.
var reportLaunchRefused = func(refused ...error) {
	for _, err := range refused {
		fmt.Fprintln(os.Stderr, "ptln:", err)
		var boundary *boundaryRefusal
		if errors.As(err, &boundary) { // the way out is the boundary's, and the refusal names it
			postNotice(err.Error() + ". It stays in the saved set until the boundary allows it, or you remove it from " + workspacePath() + ".")
			continue
		}
		var opencode *eng.OpencodeNoModelFlag
		if errors.As(err, &opencode) { // saved on a model by opencode 1: --model is not the way back
			postNotice(err.Error() + ". It stays in the saved set and is refused each time. To run it on that model, put the \"model\" in its project's opencode.json, start it with `ptln new opencode <dir>` (no --model), and remove the saved one from " + workspacePath() + ".")
			continue
		}
		postNotice(err.Error() + ". It stays in the saved set; relaunch it with `ptln new <engine> --model <id>`, or remove it from " + workspacePath() + ".")
	}
	showNotices(false)
}

// specModel is the model to show for a session with no live reading: the one partyline started
// it on, else the one its history named when the tab was opened.
func specModel(sp Spec) string {
	if sp.LaunchModel != "" {
		return sp.LaunchModel
	}
	return sp.Model
}

// activeSessionModel is the model the focused session was started on, for a menu that is about to
// relaunch or fork it from a fresh argv. The pane's Spec is asked first; a pane tagged by a build
// that did not know LaunchModel has none, so the model flag on its argv is read instead.
func activeSessionModel(mx sessionMenuTarget, argv []string) string {
	if m := mx.ActiveLaunchModel(); m != "" || len(argv) == 0 {
		return m
	}
	_, dir, _, _, _ := mx.ActiveLaunch()
	m, _ := eng.ArgvModelIn(dir, filepath.Base(argv[0]), argv)
	return m
}
