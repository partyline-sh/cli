package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	eng "partyline.sh/partyline/internal/engine"
)

// The engine and model steps of the ctrl-\ new-session flow.

// newSessionEngines is the engines the flow offers: the four it always has, then opencode and
// goose when they are installed here.
func newSessionEngines() []string {
	engines := []string{"claude", "codex", "gemini", "antigravity"}
	for _, e := range []string{"opencode", "goose"} {
		if _, err := exec.LookPath(launcherEngineBin(e)); err == nil {
			engines = append(engines, e)
		}
	}
	return engines
}

// sessionModelListLimit is how long the flow waits for an engine to list its models. A listing
// that is slow or fails costs the list, never the flow: the default and free text remain.
const sessionModelListLimit = 2 * time.Second

// listSessionModels asks the engine what it can run. A variable so a test can stand in for it.
var listSessionModels = func(engine string) []string {
	return eng.ListModelsWithin(engine, sessionModelListLimit)
}

// sessionModelNotice says what the popup is waiting for, between two forms. A variable so a test
// can read it.
var sessionModelNotice = func(line string) { fmt.Fprint(os.Stdout, "\r\n"+line+"\r\n") }

const (
	sessionModelDefault = "default model"
	sessionModelTyped   = "type a model id…"
)

// sessionModelChoices is the model step's list: the default, free text, then whatever the engine
// listed that could be a model id.
func sessionModelChoices(tool string) []string {
	choices := []string{sessionModelDefault, sessionModelTyped}
	if eng.CanListModels(tool) {
		sessionModelNotice("  listing " + tool + " models…") // the listing can take the whole limit
	}
	return append(choices, sessionModelIDs(tool)...)
}

// sessionModelIDs is what the engine listed that could be a model id. The task form's Model
// field cycles through the same (tmux_menu_dispatch_opts.go).
func sessionModelIDs(tool string) []string {
	var ids []string
	for _, id := range listSessionModels(tool) {
		if eng.ValidateModel(id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// pickSessionModel asks which model to start on. "" is the engine's default. An engine partyline
// cannot set a model for has no step at all. ok=false means cancelled, or a typed id was refused
// (the refusal is shown): either way the flow unwinds and nothing is started.
func pickSessionModel(tool string) (string, bool) {
	if spec, ok := eng.ForProgram(tool); !ok || len(spec.ModelFlags) == 0 || checkSessionModel(tool, "any") != nil {
		return "", true // no flag for it, or none this version takes (opencode 2: internal/engine/opencode.go)
	}
	choices := sessionModelChoices(tool)
	n, ok := Pick("model", choices, func(c string) string { return c })
	if !ok {
		return "", false
	}
	switch choices[n] {
	case sessionModelDefault:
		return "", true
	case sessionModelTyped:
		id, ok := Input("model id", "")
		if !ok {
			return "", false
		}
		if err := checkSessionModel(tool, id); err != nil {
			noteForm("New / Run", []string{"✗ " + err.Error()})
			return "", false
		}
		return id, true
	}
	return choices[n], true
}
